package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Trusted runners use the worker CLI. The HTTP API accepts no runner commands,
// host paths or scripts.
type sourceBinding struct {
	Project int64            `json:"project_id,string"`
	Kind    string           `json:"kind"`
	Commit  string           `json:"commit"`
	SHA     string           `json:"sha"`
	Extras  []sourceRevision `json:"extra_sources,omitempty"`
}

type jobKey struct {
	Project int64 `json:"project_id,string"`
	Run     int64 `json:"run_id,string"`
}

type assignment struct {
	jobKey
	Extras          []sourceRevision `json:"extra_sources,omitempty"`
	Kind            string           `json:"kind"`
	Commit          string           `json:"commit"`
	SHA             string           `json:"sha"`
	Attempt         int              `json:"attempt"`
	Stages          []string         `json:"stages"`
	PipelineVersion int64            `json:"pipeline_version,string"`
	PipelineID      string           `json:"pipeline_id,omitempty"`
	PipelineName    string           `json:"pipeline_name,omitempty"`
	Groups          [][]string       `json:"groups,omitempty"`
	Branches        branchPlan       `json:"branches,omitempty"`
	TaskOptions     taskOptions      `json:"task_options,omitempty"`
}

// CLI claims and Kubernetes Jobs use the same wire format. Execution
// reports use the original template kind, without protocol markers.
func (a assignment) forExecutor() assignment {
	a.Kind, _, _ = strings.Cut(a.Kind, "+")
	// Older Job images must reject unknown execution semantics before
	// starting tasks, even when they silently ignore new JSON fields.
	if len(a.Branches) > 0 {
		a.Kind += "+branches"
	}
	var inputs, coverage bool
	for _, task := range a.TaskOptions {
		inputs = inputs || len(task.Inputs) > 0
		coverage = coverage || task.MinCoverage.enabled
	}
	if inputs {
		a.Kind += "+inputs"
	}
	if coverage {
		a.Kind += "+coverage"
	}
	return a
}

type result struct {
	jobKey
	Attempt  int    `json:"attempt"`
	Artifact []byte `json:"artifact"`
	Reason   string `json:"reason"`
}

func readCommand(in io.Reader, dest any) error {
	// Enough for a 2 MiB base64 artifact and small metadata. Never log payloads.
	const limit = 3 << 20
	raw, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil || len(raw) > limit {
		return errors.New("cannot read runner input or input too large")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid runner input")
	}
	return nil
}

func Command(ctx context.Context, db *pgxpool.Pool, cmd string, in io.Reader, out io.Writer) error {
	var response any = struct{}{}
	switch cmd {
	case "bind":
		var source sourceBinding
		if err := readCommand(in, &source); err != nil {
			return err
		}
		if err := source.bind(ctx, db); err != nil {
			return err
		}
	case "pending":
		var empty struct{}
		if err := readCommand(in, &empty); err != nil {
			return err
		}
		list, err := pending(ctx, db)
		if err != nil {
			return err
		}
		response = list
	case "progress":
		var change progress
		if err := readCommand(in, &change); err != nil {
			return err
		}
		if err := change.report(ctx, db); err != nil {
			return err
		}
	case "claim":
		var key jobKey
		if err := readCommand(in, &key); err != nil {
			return err
		}
		job, err := key.transition(ctx, db, nil)
		if err != nil {
			return err
		}
		response = job.forExecutor()
	case "finish":
		var r result
		if err := readCommand(in, &r); err != nil {
			return err
		}
		r.Reason = strings.TrimSpace(r.Reason)
		if r.Attempt <= 0 || (r.Reason == "" && len(r.Artifact) == 0) ||
			(r.Reason != "" && (r.Artifact != nil || utf8.RuneCountInString(r.Reason) > 500 || strings.ContainsRune(r.Reason, 0))) {
			return errors.New("expected an attempt and exactly one validated ZIP or failure reason")
		}
		if _, err := r.transition(ctx, db, &r); err != nil {
			return err
		}
	default:
		return errors.New("expected bind, pending, claim, progress or finish")
	}
	return json.NewEncoder(out).Encode(response)
}

var gitCommit = regexp.MustCompile("^[0-9a-f]{40}$")
var sourceDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func (s sourceBinding) bind(ctx context.Context, db *pgxpool.Pool) error {
	return s.bindFor(ctx, db, "")
}

// A webhook targeting a named CI may update the project snapshot only
// while that CI is active and still inherits the project binding.
func (s sourceBinding) bindFor(ctx context.Context, db *pgxpool.Pool, inheritedBy string) error {
	if s.Project <= 0 || !validSourceKind(s.Kind) || !gitCommit.MatchString(s.Commit) || !sourceDigest.MatchString(s.SHA) || !validRevisions(s.Extras) {
		return errors.New("invalid project or Git snapshot")
	}
	if s.Extras == nil {
		s.Extras = []sourceRevision{}
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -s.Project); err != nil {
			return err
		}
		old, err := current(ctx, tx, s.Project)
		if err != nil {
			return err
		}
		if inheritedBy != "" {
			var allowed bool
			err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM named_pipeline n WHERE n.project_id=$1 AND n.id=$2
                AND n.kind IN ($3,'archive') AND NOT n.archived AND n.source_request IS NULL
                AND NOT EXISTS(SELECT FROM pipeline_source s WHERE s.project_id=$1 AND s.pipeline_id=n.id))`,
				s.Project, inheritedBy, s.Kind).Scan(&allowed)
			if err != nil {
				return err
			}
			if !allowed || old.Template != "local-"+s.Kind+"@1" {
				return errors.New("pipeline no longer inherits this project source")
			}
		}
		if old.Template == "local-"+s.Kind+"@1" && old.Source == "git@"+s.Commit && old.sha == s.SHA && slices.Equal(old.extras, s.Extras) {
			return nil
		}
		required, err := inheritedOptions(ctx, tx, s.Project, s.Kind)
		if err != nil {
			return err
		}
		if !required.available(s.Extras) {
			return errors.New("a pipeline still uses a removed repository alias")
		}
		busy, err := sourceBusy(ctx, tx, s.Project, 0)
		if err != nil {
			return err
		}
		if busy {
			return errors.New("cannot change binding with unfinished builds")
		}
		// A template or extra-source change can keep the same archive digest.
		// Fence both queued syncs and leased responses under the binding lock.
		if _, err = tx.Exec(ctx, `UPDATE project_repository SET state='failed', error='source_changed',
            lease_until=NULL,version=version+1 WHERE project_id=$1 AND operation='sync' AND state='pending' AND requested_pipeline_id IS NULL`, s.Project); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO local_source(project_id,kind,git_commit,archive_sha,extra_sources)
            VALUES ($1,$2,$3,$4,$5) ON CONFLICT(project_id) DO UPDATE
            SET kind=EXCLUDED.kind,git_commit=EXCLUDED.git_commit,archive_sha=EXCLUDED.archive_sha,extra_sources=EXCLUDED.extra_sources,repository_id=NULL,source_ref='',source_repositories='[]'`, s.Project, s.Kind, s.Commit, s.SHA, s.Extras)
		return err
	})
}

const maxRunning = 2

var errNoCapacity = errors.New("build capacity in use")

// Multiple Workers can observe the same spare slot during a rolling update.
// Serialize only claims, not Kubernetes calls or uploads. Under READ COMMITTED,
// counting after acquiring the lock sees the previous claimant's commit.
func reserveCapacity(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(869208, 1)"); err != nil {
		return err
	}
	var busy bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM build_run WHERE status='running' OFFSET $1)", maxRunning-1).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return errNoCapacity
	}
	return nil
}

const pendingCriteria = `status='pending' AND template_ref IN ` + supportedTemplatesSQL + `
    AND (runtime_sources IS NULL OR sha<>'') AND created_at>now()-interval '20 minutes'`

// The terminal state has already been committed. Dispatch may continue with
// the next pending run without spending a slot on this one.
var errRejectedRun = errors.New("queued run rejected")

var errQueueEmpty = errors.New("no available queued builds")

// Pick the oldest available row while holding the capacity lock. A cancel
// may already hold the run lock, and a binding update may have taken the
// exclusive advisory lock first. Never wait for either in reverse order.
func nextPending(ctx context.Context, tx pgx.Tx) (jobKey, error) {
	blocked := []int64{}
	for {
		var key jobKey
		var ready bool
		err := tx.QueryRow(ctx, `WITH candidate AS MATERIALIZED (
            SELECT project_id,id FROM build_run WHERE `+pendingCriteria+`
            AND project_id<>ALL($1::bigint[]) ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED
        ) SELECT project_id,id,pg_try_advisory_xact_lock_shared(-project_id) FROM candidate`, blocked).
			Scan(&key.Project, &key.Run, &ready)
		if errors.Is(err, pgx.ErrNoRows) {
			return jobKey{}, errQueueEmpty
		}
		if err != nil || ready {
			return key, err
		}
		blocked = append(blocked, key.Project)
	}
}

func (key jobKey) transition(ctx context.Context, db *pgxpool.Pool, r *result) (assignment, error) {
	return transitionRun(ctx, db, &key, r, nil)
}

// A nil request is only used by the queue dispatcher. Explicit CLI claims
// and attempt callbacks must always address exactly the requested run.
func transitionRun(ctx context.Context, db *pgxpool.Pool, requested *jobKey, r *result, publish func() error) (assignment, error) {
	var a assignment
	// Inspect the ZIP before taking database locks. Match its format to the
	// stored template below, never to a template supplied by the uploader.
	var filename string
	if r != nil && r.Reason == "" {
		var err error
		if filename, err = inspectZIP(r.Artifact); err != nil {
			return a, err
		}
	}
	var rejected error
	err := pgx.BeginTxFunc(ctx, db, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if r == nil {
			if err := reserveCapacity(ctx, tx); err != nil {
				return err
			}
		}
		var key jobKey
		if requested != nil {
			key = *requested
		} else {
			var err error
			key, err = nextPending(ctx, tx)
			if err != nil {
				return err
			}
		}
		src, err := current(ctx, tx, key.Project)
		if err != nil {
			return err
		}
		var actual binding
		var author int64
		var state string
		var attempt int
		var rerun bool
		var snapshot run
		var raw storedSnapshot
		var version int64
		var pid, name, baseSHA string
		var runtimeJSON json.RawMessage
		err = tx.QueryRow(ctx, `SELECT created_by,status,attempt,template_ref,source_ref,sha,extra_sources,rerun_of IS NOT NULL,stages,pipeline_version,stage_status,stage_groups,stage_branches,task_options,coalesce(pipeline_id::text,'default'),pipeline_name,
            source_base_sha,runtime_sources
            FROM build_run WHERE project_id=$1 AND id=$2 FOR UPDATE`, key.Project, key.Run).
			Scan(&author, &state, &attempt, &actual.Template, &actual.Source, &actual.sha, &raw.extras, &rerun, &snapshot.Stages, &version, &raw.states, &raw.groups, &raw.branches, &raw.options, &pid, &name, &baseSHA, &runtimeJSON)
		if err != nil {
			return err
		}
		src, err = src.withSources(ctx, tx, key.Project, pid)
		if err != nil {
			return err
		}
		src = src.forPipeline(pid, actual.Template)
		temporary := runtimeJSON != nil
		if (r == nil && (state != "pending" || temporary && actual.sha == "")) || (r != nil && (state != "running" || attempt != r.Attempt)) {
			return errors.New("job is unavailable or attempt changed")
		}
		if !raw.load(&snapshot) || !defaultPipeline(actual.Template).accepts(snapshot.Stages) {
			rejected = errRejectedRun
			_, err = tx.Exec(ctx, `UPDATE build_run SET status='failed', reason='流水线快照已失效，请检查配置后重新构建', lease_until=NULL WHERE id=$1`, key.Run)
			return err
		}
		actual.extras = snapshot.Extras
		access, err := membership(ctx, tx, key.Project, author)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// An independent pipeline may be the project's only source. If no
		// binding survives, fail the stale row instead of blocking the queue.
		validSource := actual.input == src.input && actual.sha == src.sha && slices.Equal(actual.extras, src.extras)
		if temporary {
			// Once fetched, execute only the immutable archive pinned to this
			// run. A later probe may legitimately see a different branch tip.
			var selection runtimeSources
			validSource = actual.Template == src.Template && src.sha == baseSHA && sourceDigest.MatchString(actual.sha) &&
				json.Unmarshal(runtimeJSON, &selection) == nil && selection.matches(actual.Source, actual.extras)
		}
		if !access.canExecute(rerun, temporary) || !src.bound() || !validSource {
			rejected = errRejectedRun
			_, err = tx.Exec(ctx, `UPDATE build_run SET status='failed',reason='当前开发者权限或项目绑定已失效',lease_until=NULL,
                stage_status=coalesce((SELECT jsonb_object_agg(key,CASE WHEN value='running' THEN 'canceled' ELSE value END)
                    FROM jsonb_each_text(stage_status)),'{}'::jsonb) WHERE id=$1`, key.Run)
			return err
		}
		if r == nil {
			a = assignment{
				jobKey: key, Stages: snapshot.Stages, Groups: snapshot.Groups, Branches: snapshot.Branches, TaskOptions: snapshot.TaskOptions,
				PipelineVersion: version, PipelineID: pid, PipelineName: name,
				Kind:   strings.TrimSuffix(strings.TrimPrefix(actual.Template, "local-"), "@1"),
				Commit: strings.TrimPrefix(actual.Source, "git@"), SHA: actual.sha, Extras: actual.extras,
			}
			return tx.QueryRow(ctx, `UPDATE build_run SET status='running',attempt=attempt+1,lease_until=clock_timestamp()+interval '20 minutes'
                WHERE id=$1 AND created_at>clock_timestamp()-interval '20 minutes' RETURNING attempt`, key.Run).Scan(&a.Attempt)
		}
		status, sha := "failed", ""
		states := snapshot.StageStatus
		for _, stage := range snapshot.Stages {
			if r.Reason == "" && states[stage] != "succeeded" {
				return errors.New("pipeline incomplete")
			}
		}
		// Legacy Jobs omit both fixed phases. New Jobs enter archive before
		// uploading, and succeed there only once the Worker validates the output.
		if r.Reason == "" && (states["prepare"] != "" || len(snapshot.Branches) > 0) {
			if states["prepare"] != "succeeded" || states["archive"] != "running" {
				return errors.New("incomplete packaging")
			}
			states["archive"] = "succeeded"
		}
		for key, stageState := range states {
			if stageState == "running" {
				states[key] = "failed"
			}
		}
		if r.Reason == "" {
			if (filename == "artifact.bin") != (actual.Template == "local-archive@1") {
				return errors.New("unexpected artifact format for build template")
			}
			// The same run lock gates delayed uploads and concurrent finish requests.
			// Publish before committing success so incomplete output is never served.
			if publish != nil {
				if err := publish(); err != nil {
					return err
				}
			}
			status, sha = "succeeded", "sha256:"+digest(r.Artifact)
		}
		tag, err := tx.Exec(ctx, `UPDATE build_run SET status=$2,artifact=$3,artifact_digest=$4,reason=$5,lease_until=NULL,stage_status=$6
             WHERE id=$1 AND lease_until>clock_timestamp()`, key.Run, status, r.Artifact, sha, r.Reason, states)
		if err == nil && tag.RowsAffected() != 1 {
			return errors.New("runner lease expired")
		}
		return err
	})
	if err != nil {
		return assignment{}, err
	}
	return a, rejected
}
