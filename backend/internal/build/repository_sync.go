package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type remoteWork struct {
	ID, Project, Version, Actor    int64
	URL, Operation, Kind, Expected string
	remoteRef
	Expired  bool
	Pipeline int64
	Sources  []queuedSource
}
type remoteResult struct {
	refs         []remoteRef
	sha, problem string
}

func (c *controller) syncRepositories(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		// The local Git connector serves one request at a time. Alternate
		// between the two queues so neither can starve the other.
		const connector = "http://127.0.0.1:8189/git"
		if err := c.processRepository(ctx, connector); err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("repository synchronization interrupted; will retry")
		}
		if err := c.processRuntimeSource(ctx, connector); err != nil && !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("run source checkout interrupted; will retry")
		}
	}
}

// A claim never holds a connection while Git is running. Incrementing the
// revision on every lease fences delayed responses from a former Worker.
func (c *controller) processRepository(ctx context.Context, connector string) error {
	var work remoteWork
	err := c.db.QueryRow(ctx, `WITH candidate AS (
  SELECT id FROM project_repository WHERE state='pending' AND (lease_until IS NULL OR lease_until<now())
  ORDER BY requested_at FOR UPDATE SKIP LOCKED LIMIT 1)
  UPDATE project_repository r SET lease_until=now()+interval '100 seconds',version=version+1
  FROM candidate WHERE r.id=candidate.id RETURNING r.id,project_id,version,requested_by,url,operation,kind,
  expected_sha,requested_ref,requested_commit,requested_at < now()-interval '10 minutes',coalesce(requested_pipeline_id,0),requested_sources`).Scan(
		&work.ID, &work.Project, &work.Version, &work.Actor, &work.URL, &work.Operation, &work.Kind, &work.Expected, &work.Ref, &work.Commit, &work.Expired, &work.Pipeline, &work.Sources)
	if err != nil {
		return err
	}
	result := remoteResult{problem: "operation_timeout"}
	if !work.Expired {
		result = c.fetchRepository(ctx, connector, work)
	}
	return pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -work.Project); err != nil {
			return err
		}
		var reserved int64
		if err := tx.QueryRow(ctx, `SELECT id FROM project_repository WHERE id=$1 AND version=$2 AND state='pending' AND enabled AND lease_until>clock_timestamp() FOR UPDATE`, work.ID, work.Version).Scan(&reserved); err != nil {
			return err
		}
		grants, err := api.ProjectGrants(ctx, tx, work.Project, work.Actor)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !slices.Contains(grants, "project.manage") {
			result.problem = "permission_revoked"
		}
		if result.problem == "" && work.Operation == "sync" {
			result.problem, err = work.publish(ctx, tx, result.sha)
			if err != nil {
				return err
			}
		}
		state := "succeeded"
		if result.problem != "" {
			state = "failed"
		}
		_, err = tx.Exec(ctx, `UPDATE project_repository SET state=$2,error=$3,lease_until=NULL,
    refs=CASE WHEN operation='probe' AND $2='succeeded' THEN $4::jsonb
              WHEN operation='probe' OR $3 IN ('ref_changed','permission_revoked','repository_not_allowed') THEN '[]'::jsonb
              ELSE refs END,version=version+1 WHERE id=$1`,
			work.ID, state, result.problem, result.refs)
		return err
	})
}

func (work remoteWork) publish(ctx context.Context, tx pgx.Tx, sha string) (string, error) {
	target, err := syncTarget(ctx, tx, work.Project, work.Pipeline, work.Kind)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && target.precondition(work.Pipeline, work.Sources) != work.Expected {
		return "source_changed", nil
	}
	if err != nil {
		return "", err
	}
	busy, err := sourceBusy(ctx, tx, work.Project, work.Pipeline)
	if err != nil {
		return "", err
	}
	if busy {
		return "source_busy", nil
	}
	selections := make([]repositorySource, len(work.Sources))
	for i, source := range work.Sources {
		selections[i] = source.repositorySource
	}
	pins, err := pinSources(ctx, tx, work.Project, work.ID, selections)
	if err != nil {
		if err.Error() == "ref_changed" {
			return "ref_changed", nil
		}
		return "", err
	}
	if !slices.Equal(pins, work.Sources) {
		return "source_changed", nil
	}
	revisions := revisionsOf(pins)
	if !target.options.available(revisions) {
		return "source_alias_missing", nil
	}
	args := []any{work.Project, target.kind, work.Commit, sha, work.ID, work.Ref, revisions, selections}
	const update = ` DO UPDATE SET kind=EXCLUDED.kind,git_commit=EXCLUDED.git_commit,archive_sha=EXCLUDED.archive_sha,
        repository_id=EXCLUDED.repository_id,source_ref=EXCLUDED.source_ref,extra_sources=EXCLUDED.extra_sources,
        source_repositories=EXCLUDED.source_repositories`
	query := `INSERT INTO local_source(project_id,kind,git_commit,archive_sha,repository_id,source_ref,extra_sources,source_repositories)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(project_id)` + update
	if work.Pipeline != 0 {
		query = `INSERT INTO pipeline_source(project_id,kind,git_commit,archive_sha,repository_id,source_ref,extra_sources,source_repositories,pipeline_id)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(project_id,pipeline_id)` + update
		args = append(args, work.Pipeline)
	}
	_, err = tx.Exec(ctx, query, args...)
	return "", err
}

func (c *controller) fetchRepository(ctx context.Context, connector string, w remoteWork) remoteResult {
	bad := remoteResult{problem: "connection_failed"}
	ctx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	data, _ := json.Marshal(map[string]any{"project": w.Project, "url": w.URL, "operation": w.Operation, "ref": w.Ref, "commit": w.Commit, "extra_sources": w.Sources})
	req, err := http.NewRequestWithContext(ctx, "POST", connector, bytes.NewReader(data))
	if err != nil {
		return bad
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return remoteResult{problem: "connector_unavailable"}
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 403:
		return remoteResult{problem: "repository_not_allowed"}
	case 409:
		return remoteResult{problem: "ref_changed"}
	case 422:
		return remoteResult{problem: "invalid_archive"}
	case 413:
		if w.Operation == "probe" {
			return remoteResult{problem: "too_many_refs"}
		}
		return remoteResult{problem: "source_too_large"}
	case 200:
	default:
		return bad
	}
	if w.Operation == "probe" {
		var refs []remoteRef
		if readCommand(io.LimitReader(res.Body, 1<<20), &refs) != nil || len(refs) == 0 || len(refs) > 2000 {
			return bad
		}
		for _, v := range refs {
			if !v.valid() {
				return bad
			}
		}
		return remoteResult{refs: refs}
	}
	sha := res.Header.Get("X-Archive-Sha256")
	if !sourceDigest.MatchString(sha) || res.Header.Get("X-Git-Commit") != w.Commit {
		return bad
	}
	path := c.source(sha)
	manifest := sourceBinding{Commit: w.Commit, Extras: revisionsOf(w.Sources)}
	if err := stageFile(path, res.Body, 32<<20, sha, func(tmp string) error {
		if !manifest.matchesManifest(tmp) {
			return errors.New("repository manifest mismatch")
		}
		return os.Rename(tmp, path)
	}); err != nil {
		return bad
	}
	return remoteResult{sha: sha}
}
