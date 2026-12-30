package build

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// A run-specific checkout uses a separate preparation lease. It neither
// consumes an executor slot nor publishes to local_source/pipeline_source.
type runtimeLease struct {
	jobKey
	until time.Time
}

func (c *controller) processRuntimeSource(ctx context.Context, connector string) error {
	var lease runtimeLease
	err := c.db.QueryRow(ctx, `WITH candidate AS (
    SELECT id FROM build_run WHERE status='pending' AND runtime_sources IS NOT NULL AND sha=''
      AND created_at>now()-interval '20 minutes'
      AND (source_lease_until IS NULL OR source_lease_until<=now())
    ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1)
    UPDATE build_run b SET source_lease_until=clock_timestamp()+interval '100 seconds'
      FROM candidate WHERE b.id=candidate.id RETURNING b.project_id,b.id,b.source_lease_until`).
		Scan(&lease.Project, &lease.Run, &lease.until)
	if err != nil {
		return err
	}
	// No database connection is held while contacting Git. An interrupted
	// Worker leaves the lease to expire so a successor can retry safely.
	var work remoteWork
	err = pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		return lease.check(ctx, tx, &work, nil)
	})
	if err != nil || work.ID == 0 {
		return err
	}
	result := c.fetchRepository(ctx, connector, work)
	return pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		return lease.check(ctx, tx, &work, &result)
	})
}

// Check the same user, repository pins and lease before fetching and before
// attaching the digest. Losing the lease must never retire a newer request.
func (l runtimeLease) check(ctx context.Context, tx pgx.Tx, work *remoteWork, result *remoteResult) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", -l.Project); err != nil {
		return err
	}
	var actor int64
	var pid, base, source string
	var selectionJSON, extrasJSON json.RawMessage
	err := tx.QueryRow(ctx, `SELECT created_by,coalesce(pipeline_id::text,'default'),source_base_sha,
      source_ref,runtime_sources,extra_sources FROM build_run
      WHERE project_id=$1 AND id=$2 AND source_lease_until=$3 AND source_lease_until>clock_timestamp()
        AND status='pending' AND sha='' AND created_at>clock_timestamp()-interval '20 minutes'
      FOR UPDATE`, l.Project, l.Run, l.until).Scan(&actor, &pid, &base, &source, &selectionJSON, &extrasJSON)
	if err != nil {
		return err
	}

	fail := func(reason string) error {
		_, err := tx.Exec(ctx, `UPDATE build_run SET status='failed',reason=$2,source_lease_until=NULL,
     stage_status='{"prepare":"failed"}' WHERE id=$1 AND source_lease_until>clock_timestamp()`, l.Run, reason)
		return err
	}
	access, err := membership(ctx, tx, l.Project, actor)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !access.canExecute(false, true) {
		return fail("当前开发者权限或项目绑定已失效")
	}

	var selection runtimeSources
	var extras []sourceRevision
	if json.Unmarshal(selectionJSON, &selection) != nil || json.Unmarshal(extrasJSON, &extras) != nil || !selection.matches(source, extras) {
		return fail("流水线快照已失效，请检查配置后重新构建")
	}
	current, err := resolveRuntimeSources(ctx, tx, l.Project, pid, base, selection)
	if err != nil {
		switch err.Error() {
		case "ref_changed", "invalid_input", "source_changed":
			return fail(checkoutFailure(err.Error()))
		default:
			return err
		}
	}
	if result == nil {
		*work = current
		return nil
	}
	if current.ID != work.ID || current.URL != work.URL || current.Version != work.Version || current.remoteRef != work.remoteRef ||
		!slices.Equal(current.Sources, work.Sources) {
		return fail(checkoutFailure("source_changed"))
	}
	if result.problem != "" {
		return fail(checkoutFailure(result.problem))
	}
	_, err = tx.Exec(ctx, `UPDATE build_run SET sha=$2,source_lease_until=NULL
    WHERE id=$1 AND source_lease_until>clock_timestamp() AND created_at>clock_timestamp()-interval '20 minutes'`, l.Run, result.sha)
	return err
}

func checkoutFailure(problem string) string {
	switch problem {
	case "ref_changed", "source_changed", "invalid_input":
		return "本次构建的分支或标签已变更，请重新探测仓库并选择版本"
	case "connector_unavailable":
		return "Git 连接器不可用，请检查 Worker 配置"
	case "repository_not_allowed":
		return "仓库未获 Git 连接器授权"
	case "source_too_large":
		return "源码归档超过 32 MiB"
	case "invalid_archive":
		return "源码归档包含不支持的文件或保留路径"
	default:
		return "拉取源码失败，请检查仓库连接后重试"
	}
}
