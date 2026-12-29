package build

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type retention struct{ count, days int }

func bundlePolicy() (retention, error) {
	var p retention
	for name, dest := range map[string]*int{"DEVOPS_BUNDLE_KEEP_COUNT": &p.count, "DEVOPS_BUNDLE_KEEP_DAYS": &p.days} {
		if v := os.Getenv(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 100000 {
				return p, errors.New("invalid bundle retention value: " + name)
			}
			*dest = n
		}
	}
	if (p.count == 0) != (p.days == 0) {
		return p, errors.New("set both bundle retention values or leave both zero")
	}
	return p, nil
}

// Never skip past a locked newer build when computing per-project rank.
// SKIP LOCKED applies only to the final candidates, not the ranking.
const candidates = `WITH ranked AS (
    SELECT id,row_number() OVER (PARTITION BY project_id ORDER BY coalesce(finished_at,created_at) DESC,id DESC) AS position
    FROM build_run WHERE status='succeeded' AND template_ref='local-stack@1'
)
SELECT b.project_id,b.id FROM build_run b JOIN ranked r ON r.id=b.id
WHERE r.position>$1 AND coalesce(b.finished_at,b.created_at)<now()-make_interval(days=>$2)
    AND b.bundle_status='retained'
    AND NOT EXISTS(SELECT FROM release_plan WHERE project_id=b.project_id AND run_id=b.id)
    AND NOT EXISTS(SELECT FROM run_image WHERE project_id=b.project_id AND run_id=b.id)
ORDER BY b.id LIMIT 16 FOR UPDATE OF b SKIP LOCKED`

func (c *controller) markBundles(ctx context.Context) error {
	tx, err := c.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, candidates, c.policy.count, c.policy.days)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[jobKey])
	if err != nil {
		return err
	}
	// A release or image may have committed after the candidate snapshot but
	// before the exclusive row lock. Recheck from a fresh statement snapshot.
	for _, k := range keys {
		_, err = tx.Exec(ctx, `UPDATE build_run SET bundle_status='pending'
            WHERE project_id=$1 AND id=$2 AND bundle_status='retained'
            AND NOT EXISTS(SELECT FROM release_plan WHERE project_id=$1 AND run_id=$2)
            AND NOT EXISTS(SELECT FROM run_image WHERE project_id=$1 AND run_id=$2)`, k.Project, k.Run)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (c *controller) cleanBundles(ctx context.Context) error {
	if c.policy.count <= 0 || c.policy.days <= 0 {
		return nil
	}
	if err := c.markBundles(ctx); err != nil {
		return err
	}
	rows, err := c.db.Query(ctx, `SELECT project_id,id FROM build_run WHERE bundle_status='pending' ORDER BY id LIMIT 64`)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[jobKey])
	if err != nil {
		return err
	}
	for _, k := range keys {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// The marker is committed first. A crash after unlink is recoverable:
		// the next pass accepts an absent file and completes the same marker.
		if err := os.Remove(c.output(k, "bundle.tar.gz")); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("bundle deletion pending", "project", k.Project, "run", k.Run, "error", err)
			continue
		}
		if _, err = c.db.Exec(ctx, `UPDATE build_run SET bundle_status='purged'
            WHERE project_id=$1 AND id=$2 AND bundle_status='pending'`, k.Project, k.Run); err != nil {
			return err
		}
	}
	return nil
}

func (c *controller) retain(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			step, cancel := context.WithTimeout(ctx, 20*time.Second)
			err := c.cleanBundles(step)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Warn("bundle cleanup failed", "error", err)
			}
		}
	}
}
