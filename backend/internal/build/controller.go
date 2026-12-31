package build

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Worker owns the PVC. Source and output paths are derived from validated IDs, not
// from the repository. Build Pods receive only a single-attempt callback token.
type controller struct {
	db             *pgxpool.Pool
	storage        string
	policy         retention
	secret         string
	cluster        *jobClient
	lastList       atomic.Pointer[time.Time]
	callbackHealth string
}

func (w *Worker) Register(mux *http.ServeMux) {
	image := os.Getenv("DEVOPS_JOB_IMAGE")
	if image == "" {
		w.configErr = errors.New("missing Job toolchain image")
		return
	}
	c := &controller{db: w.pool, storage: "/delivery", callbackHealth: "http://worker:8081/readyz"}
	key, err := os.ReadFile("/run/runner/runner")
	c.secret = strings.TrimSpace(string(key))
	if err != nil || !sourceDigest.MatchString(c.secret) {
		w.configErr = errors.New("missing runner credential")
		return
	}
	if c.policy, err = bundlePolicy(); err != nil {
		w.configErr = err
		return
	}
	if c.cluster, err = inCluster(image); err != nil {
		w.configErr = err
		return
	}
	if err := os.MkdirAll(filepath.Join(c.storage, "sources"), 0700); err != nil {
		w.configErr = err
		return
	}
	w.controller = c
	mux.HandleFunc("POST /operator/bind", c.bind)
	mux.HandleFunc("GET /operator/runs/{project}/{run}/{file}", c.download)
	mux.HandleFunc("POST /jobs/{project}/{run}/{attempt}/{op}", c.callback)
}

func authorized(r *http.Request, secret string) bool {
	return secret != "" && hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret))
}

func (c *controller) token(key jobKey, attempt int) string {
	mac := hmac.New(sha256.New, []byte(c.secret))
	fmt.Fprintf(mac, "devops-job/%d/%d/%d", key.Project, key.Run, attempt)
	return hex.EncodeToString(mac.Sum(nil))
}

func (c *controller) source(sha string) string {
	return filepath.Join(c.storage, "sources", sha+".tar")
}

func (c *controller) output(key jobKey, file string) string {
	return filepath.Join(c.storage, "runs", fmt.Sprintf("%d-%d", key.Project, key.Run), file)
}

func requestKey(r *http.Request) (jobKey, bool) {
	project, e1 := strconv.ParseInt(r.PathValue("project"), 10, 64)
	run, e2 := strconv.ParseInt(r.PathValue("run"), 10, 64)
	return jobKey{Project: project, Run: run}, e1 == nil && e2 == nil && run > 0 && project > 0
}

func store(path string, data io.Reader, limit int64, expected string) error {
	return stageFile(path, data, limit, expected, func(tmp string) error { return os.Rename(tmp, path) })
}

// Read and validate the upload before reserving a database connection.
func stageFile(path string, data io.Reader, limit int64, expected string, publish func(string) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".upload-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(data, limit+1))
	closed := f.Close()
	if err != nil || closed != nil || n == 0 || n > limit || (expected != "" && hex.EncodeToString(hash.Sum(nil)) != expected) {
		return errors.New("upload length, digest or write error")
	}
	return publish(f.Name())
}

func (c *controller) receiveBundle(ctx context.Context, key jobKey, attempt int, body io.Reader) error {
	path := c.output(key, "bundle.tar.gz")
	return stageFile(path, body, 96<<20, "", func(tmp string) error {
		return pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
			var author int64
			err := tx.QueryRow(ctx, `SELECT created_by FROM build_run
                WHERE project_id=$1 AND id=$2 AND attempt=$3 AND status='running'
                AND template_ref='local-stack@1' AND lease_until>clock_timestamp() FOR UPDATE`,
				key.Project, key.Run, attempt).Scan(&author)
			if err != nil {
				return err
			}
			allowed, err := key.canExecute(ctx, tx, author)
			if err != nil {
				return err
			}
			if !allowed {
				return errors.New("build permission no longer available")
			}
			return os.Rename(tmp, path)
		})
	})
}

func (c *controller) bind(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, c.secret) {
		http.Error(w, "operator credential required", 401)
		return
	}
	q := r.URL.Query()
	id, err := strconv.ParseInt(q.Get("project_id"), 10, 64)
	source := sourceBinding{Project: id, Kind: q.Get("kind"), Commit: q.Get("commit"), SHA: q.Get("sha")}
	if q.Has("extra_sources") {
		if len(q["extra_sources"]) != 1 || len(q.Get("extra_sources")) > 1024 ||
			readCommand(strings.NewReader(q.Get("extra_sources")), &source.Extras) != nil || len(source.Extras) == 0 || !validRevisions(source.Extras) {
			http.Error(w, "invalid extra sources", 400)
			return
		}
	}
	inheritedBy := q.Get("inherited_by")
	if q.Has("inherited_by") && (len(q["inherited_by"]) != 1 || !validNumber(inheritedBy, 1)) {
		http.Error(w, "invalid pipeline", 400)
		return
	}
	if err != nil || id <= 0 || !sourceDigest.MatchString(source.SHA) || !gitCommit.MatchString(source.Commit) ||
		!validSourceKind(source.Kind) {
		http.Error(w, "invalid binding", 400)
		return
	}
	if err = store(c.source(source.SHA), r.Body, 32<<20, source.SHA); err != nil {
		http.Error(w, "archive rejected; check size, digest and storage", 422)
		return
	}
	if !source.matchesManifest(c.source(source.SHA)) {
		http.Error(w, "source manifest mismatch", 422)
		return
	}
	if err = source.bindFor(r.Context(), c.db, inheritedBy); err != nil {
		http.Error(w, "cannot bind project; check project ID and pending builds", 409)
		return
	}
	w.WriteHeader(200)
}

func (c *controller) download(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, c.secret) {
		http.Error(w, "operator credential required", 401)
		return
	}
	key, ok := requestKey(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var state, bundle string
	err := c.db.QueryRow(r.Context(), "SELECT status,bundle_status FROM build_run WHERE project_id=$1 AND id=$2", key.Project, key.Run).Scan(&state, &bundle)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	w.Header().Set("Cache-Control", "no-store")
	switch name {
	case "state":
		_, _ = io.WriteString(w, state)
		return
	case "build.log":
	case "build.json", "artifact.zip", "bundle.tar.gz":
		if name == "bundle.tar.gz" && bundle != "retained" {
			http.Error(w, "bundle expired", http.StatusGone)
			return
		}
		if state != "succeeded" {
			http.Error(w, "build not successful", 409)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeFile(w, r, c.output(key, name))
}

// Apply the same permission check to Job callbacks and reconciliation.
// In particular, a lost management grant must also stop source downloads.
const allowedJobSQL = `coalesce(p.active AND (p.is_admin OR grants_for(m.roles) @>
    CASE WHEN b.runtime_sources IS NOT NULL THEN ARRAY['pipeline.view','pipeline.run','project.manage']
         WHEN b.rerun_of IS NULL THEN ARRAY['pipeline.view','pipeline.run']
         ELSE ARRAY['pipeline.view','pipeline.run','pipeline.rerun'] END),false)
    AND ci_run_allowed(b.project_id,b.pipeline_id,b.created_by)
    AND (b.runtime_sources IS NULL OR (b.rerun_of IS NULL AND b.source_base_sha = coalesce(
        (SELECT archive_sha FROM pipeline_source WHERE project_id=b.project_id AND pipeline_id=b.pipeline_id),
        (SELECT archive_sha FROM local_source WHERE project_id=b.project_id),'')))`

const jobActorSQL = ` FROM build_run b LEFT JOIN member m ON m.project_id=b.project_id AND m.principal_id=b.created_by
    LEFT JOIN principal p ON p.id=b.created_by`

func (c *controller) activeSource(ctx context.Context, key jobKey, attempt int) (string, error) {
	var sha string
	err := c.db.QueryRow(ctx, `SELECT b.sha`+jobActorSQL+`
		WHERE b.project_id=$1 AND b.id=$2 AND b.status='running' AND b.attempt=$3
		AND b.lease_until>clock_timestamp() AND `+allowedJobSQL, key.Project, key.Run, attempt).Scan(&sha)
	return sha, err
}

func (c *controller) callback(w http.ResponseWriter, r *http.Request) {
	key, ok := requestKey(r)
	attempt, err := strconv.Atoi(r.PathValue("attempt"))
	if !ok || err != nil || attempt < 1 || !authorized(r, c.token(key, attempt)) {
		http.Error(w, "unknown attempt", 401)
		return
	}
	sha, err := c.activeSource(r.Context(), key, attempt)
	if err != nil || !sourceDigest.MatchString(sha) {
		http.Error(w, "inactive build", 409)
		return
	}
	switch r.PathValue("op") {
	case "source":
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, c.source(sha))
		return
	case "progress":
		var change struct {
			Stage    string          `json:"stage"`
			Status   string          `json:"status"`
			Tests    *taskTestReport `json:"test_report"`
			Coverage *coverageReport `json:"coverage_report"`
		}
		if err = readCommand(http.MaxBytesReader(w, r.Body, 512<<10), &change); err == nil {
			p := progress{key, attempt, change.Stage, change.Status}
			if change.Tests != nil {
				err = change.Tests.validate(c, p)
			}
			if err == nil {
				err = p.reportResults(r.Context(), c.db, change.Tests, change.Coverage)
			}
		}
	case "bundle":
		err = c.receiveBundle(r.Context(), key, attempt, r.Body)
	case "log", "tail":
		err = c.receiveLog(r.Context(), key, attempt, r.Body, r.PathValue("op") == "log")
	case "finish":
		err = c.finish(r.Context(), key, attempt, r.Body)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		slog.Warn("build callback failed", "run", key.Run, "operation", r.PathValue("op"), "error", err)
		http.Error(w, "update rejected", 409)
		return
	}
	w.WriteHeader(200)
}

func appendLog(path string, data io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if stat.Size() >= 1<<20 {
		return nil
	}
	_, err = io.Copy(f, io.LimitReader(data, (1<<20)-stat.Size()))
	return err
}

func (c *controller) finish(ctx context.Context, key jobKey, attempt int, body io.Reader) error {
	var in struct {
		Artifact []byte          `json:"artifact"`
		Report   json.RawMessage `json:"report"`
		Reason   string          `json:"reason"`
	}
	if err := readCommand(body, &in); err != nil {
		return err
	}
	var publish func() error
	if in.Reason != "" {
		if len(in.Reason) > 500 || strings.ContainsRune(in.Reason, 0) || in.Artifact != nil {
			return errors.New("invalid failure report")
		}
	} else {
		var report struct {
			assignment
			ArtifactDigest string `json:"artifact_digest"`
			BundleDigest   string `json:"bundle_digest"`
		}
		if json.Unmarshal(in.Report, &report) != nil || report.jobKey != key || report.Attempt != attempt ||
			report.ArtifactDigest != "sha256:"+digest(in.Artifact) {
			return errors.New("invalid build report")
		}
		// Reports for serial builds already dispatched by an older Worker
		// have neither an explicit grouping nor a pipeline identifier.
		if report.PipelineID == "" {
			report.PipelineID, report.PipelineName = "default", "Default"
		}
		if len(report.Groups) == 0 {
			report.Groups = serial(report.Stages)
		}
		if report.Branches == nil {
			report.Branches = branchPlan{}
		}
		if report.Extras == nil {
			report.Extras = []sourceRevision{}
		}
		if report.TaskOptions == nil {
			report.TaskOptions = taskOptions{}
		}
		var matches bool
		err := c.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM build_run WHERE project_id=$1 AND id=$2 AND attempt=$3
            AND template_ref=$4 AND source_ref=$5 AND sha=$6 AND stages=$7 AND pipeline_version=$8
            AND coalesce(pipeline_id::text,'default')=$9 AND pipeline_name=$10
            AND stage_branches=$15 AND extra_sources=$14 AND task_options=$13 AND (stage_groups=$11 OR (stage_groups='[]' AND $12)))`,
			key.Project, key.Run, attempt, "local-"+report.Kind+"@1", "git@"+report.Commit, report.SHA, report.Stages, report.PipelineVersion, report.PipelineID, report.PipelineName, report.Groups, len(report.Groups) == len(report.Stages), report.TaskOptions, report.Extras, report.Branches).Scan(&matches)
		if err != nil {
			return err
		}
		if !matches {
			return errors.New("report does not match assigned snapshot")
		}
		publish = func() error {
			if report.Kind == "stack" {
				f, err := os.Open(c.output(key, "bundle.tar.gz"))
				if err != nil {
					return err
				}
				hash := sha256.New()
				_, err = io.Copy(hash, f)
				f.Close()
				if err != nil || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != report.BundleDigest {
					return errors.New("invalid output bundle digest")
				}
			}
			if err := store(c.output(key, "artifact.zip"), bytes.NewReader(in.Artifact), 2<<20, ""); err != nil {
				return err
			}
			return store(c.output(key, "build.json"), bytes.NewReader(in.Report), 3<<20, "")
		}
	}
	_, err := transitionRun(ctx, c.db, &key, &result{jobKey: key, Attempt: attempt, Artifact: in.Artifact, Reason: in.Reason}, publish)
	return err
}

// Reconcile the PostgreSQL lease with the Kubernetes Job. A canceled run must
// terminate the running Pod, including any command that is still in progress.
func (c *controller) reconcile(ctx context.Context) error {
	jobs, err := c.cluster.list(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	c.lastList.Store(&now)
	// Query running leases once. A terminal Job may remain visible for a few
	// minutes while the TTL controller collects it.
	type lease struct {
		Project, Run      int64
		Attempt           int
		PastDispatchGrace bool
		Allowed           bool
	}
	rows, err := c.db.Query(ctx, `SELECT b.project_id,b.id,b.attempt,
        b.lease_until < now()+interval '19 minutes',
        `+allowedJobSQL+jobActorSQL+` WHERE b.status='running'`)
	if err != nil {
		return err
	}
	leases, err := pgx.CollectRows(rows, pgx.RowToStructByPos[lease])
	if err != nil {
		return err
	}
	running := make(map[string]lease, len(leases))
	for _, l := range leases {
		running[jobName(jobKey{l.Project, l.Run}, l.Attempt)] = l
	}
	active := len(running)
	for _, job := range jobs {
		key, attempt, valid := job.identity()
		if !valid {
			continue
		}
		l, ok := running[job.Metadata.Name]
		delete(running, job.Metadata.Name)
		if !ok || !l.Allowed {
			if !ok && !job.terminal() {
				// The receipt can commit just before the build container exits.
				// Let successful Jobs complete normally and retain them for TTL cleanup.
				var succeeded bool
				err = c.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM build_run WHERE
                    project_id=$1 AND id=$2 AND attempt=$3 AND status='succeeded')`,
					key.Project, key.Run, attempt).Scan(&succeeded)
				if err != nil {
					return err
				}
				if succeeded {
					continue
				}
			}
			if !job.terminal() {
				if err := c.cluster.remove(ctx, job.Metadata.Name); err != nil {
					return err
				}
			}
			if ok {
				_, _ = key.transition(ctx, c.db, &result{jobKey: key, Attempt: attempt, Reason: "Build permission changed"})
			}
			continue
		}
		if job.terminal() {
			_, _ = key.transition(ctx, c.db, &result{jobKey: key, Attempt: attempt, Reason: "Kubernetes Job ended without a completion report"})
		}
	}
	// A claim may not yet have a visible Job. Only authorized attempts get
	// the dispatch grace period. Retire revoked leases without replaying them.
	for _, l := range running {
		if !l.Allowed || l.PastDispatchGrace {
			key := jobKey{l.Project, l.Run}
			reason := "Kubernetes Job no longer exists"
			if !l.Allowed {
				reason = "Build permission changed"
			}
			_, _ = key.transition(ctx, c.db, &result{jobKey: key, Attempt: l.Attempt, Reason: reason})
		}
	}
	if active >= maxRunning {
		return nil
	}
	// The first successful list must make the local readiness probe eligible
	// before testing the Service. Otherwise a cold Worker could wait for its
	// own EndpointSlice forever. Do no network I/O under the claim lock.
	var queued bool
	if err := c.db.QueryRow(ctx, "SELECT EXISTS(SELECT FROM build_run WHERE "+pendingCriteria+")").Scan(&queued); err != nil || !queued {
		return err
	}
	if c.callbackHealth != "" {
		if err := probeCallback(ctx, c.callbackHealth); err != nil {
			return err
		}
	}
	// One Worker can fill both free slots. Every claim independently checks
	// capacity, even when concurrent Workers observed this same snapshot.
	// Bound work per reconciliation even if many old snapshots are invalid.
	for attempts := 0; active < maxRunning && attempts < maxRunning+8; attempts++ {
		job, err := transitionRun(ctx, c.db, nil, nil, nil)
		if errors.Is(err, errRejectedRun) {
			continue
		}
		if errors.Is(err, errQueueEmpty) || errors.Is(err, errNoCapacity) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := c.dispatch(ctx, job); err != nil {
			return err
		}
		active++
	}
	return nil
}

// Use a fresh connection to the same Service as the Job relay. A cached
// connection to a draining Pod does not prove that new callbacks can connect.
var callbackProbe = &http.Client{
	Transport:     &http.Transport{DisableKeepAlives: true},
	Timeout:       2 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func probeCallback(ctx context.Context, endpoint string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Host = "localhost"
	res, err := callbackProbe.Do(req)
	if err != nil {
		return fmt.Errorf("callback service is not ready: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return fmt.Errorf("callback service readiness returned HTTP %d", res.StatusCode)
	}
	return nil
}

func (c *controller) dispatch(ctx context.Context, job assignment) error {
	key := job.jobKey
	// Claim and Job creation deliberately span separate transactions.
	// Recheck before the POST and gate every callback independently.
	sha, err := c.activeSource(ctx, key, job.Attempt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err != nil || sha != job.SHA {
		_, _ = key.transition(ctx, c.db, &result{jobKey: key, Attempt: job.Attempt, Reason: "Build permission changed"})
		return nil
	}
	if _, err = os.Stat(c.source(job.SHA)); err != nil {
		err = errors.New("source snapshot missing; rebind this project")
	} else if err = appendLog(c.output(key, "build.log"), strings.NewReader("Dispatching "+jobName(key, job.Attempt)+"\n")); err == nil {
		err = c.cluster.create(ctx, job, c.token(key, job.Attempt))
		if errors.Is(err, errCreateUncertain) {
			// The next listing reconciles this attempt. Never replay a POST
			// or fail a running Job just because its acknowledgement was lost.
			slog.Warn("awaiting Job confirmation", "run", key.Run, "error", err)
			return nil
		}
	}
	if err != nil {
		_, _ = key.transition(ctx, c.db, &result{jobKey: key, Attempt: job.Attempt, Reason: "Dispatch failed: " + err.Error()})
	}
	return err
}

func (c *controller) run(ctx context.Context) {
	for ctx.Err() == nil {
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.reconcile(step)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("Kubernetes reconciliation failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
