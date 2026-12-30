package build

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type grants []string

func (g grants) canView() bool   { return slices.Contains(g, "pipeline.view") }
func (g grants) canCancel() bool { return g.canView() && slices.Contains(g, "pipeline.cancel") }
func (g grants) canDispatch(rerun bool) bool {
	return g.canView() && slices.Contains(g, "pipeline.run") && (!rerun || slices.Contains(g, "pipeline.rerun"))
}

func (g grants) canExecute(rerun, temporary bool) bool {
	return g.canDispatch(rerun) && (!temporary || !rerun && slices.Contains(g, "project.manage"))
}

func membership(ctx context.Context, tx pgx.Tx, project, user int64) (grants, error) {
	return api.ProjectGrants(ctx, tx, project, user)
}

// Only the runner can execute a build. Retire unsupported queued jobs and
// expired leases atomically, without redispatching external work.
func process(ctx context.Context, pool *pgxpool.Pool) error {
	tag, err := pool.Exec(ctx, `WITH stale AS (
        SELECT id FROM build_run WHERE
            (status='pending' AND (template_ref NOT IN `+supportedTemplatesSQL+`
                OR created_at<=now()-interval '20 minutes'))
            OR (status='running' AND lease_until<=now())
        ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1
    )
    UPDATE build_run b SET status='failed',lease_until=NULL,source_lease_until=NULL,
        reason=CASE WHEN template_ref IN `+supportedTemplatesSQL+`
            THEN '运行器任务已超时' ELSE '原始构建模板已不可用' END,
        stage_status=coalesce((SELECT jsonb_object_agg(key,
                CASE WHEN value='running' THEN 'failed' ELSE value END)
            FROM jsonb_each_text(b.stage_status)), '{}'::jsonb)
    FROM stale WHERE b.id=stale.id`)
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

type Worker struct {
	controller *controller
	configErr  error
	pool       *pgxpool.Pool
	lastPoll   atomic.Pointer[time.Time]
}

func NewWorker(pool *pgxpool.Pool) *Worker { return &Worker{pool: pool} }

// A single poll can run for up to ten seconds. A stalled loop must not
// appear healthy just because the HTTP listener still reaches PostgreSQL.
func (w *Worker) progressing() bool {
	if w.controller != nil {
		listed := w.controller.lastList.Load()
		if listed == nil || time.Since(*listed) >= 30*time.Second {
			return false
		}
	}
	last := w.lastPoll.Load()
	return last != nil && time.Since(*last) < 15*time.Second
}

func (w *Worker) Ready(ctx context.Context) bool {
	if !w.progressing() {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_, err := w.pool.Exec(probe, "SELECT id FROM build_run LIMIT 0")
	return err == nil && w.progressing()
}

func (w *Worker) Run(ctx context.Context) error {
	if w.configErr != nil {
		return w.configErr
	}
	if w.controller != nil {
		child, stop := context.WithCancel(ctx)
		var tasks sync.WaitGroup
		tasks.Go(func() { w.controller.run(child) })
		tasks.Go(func() { w.controller.syncRepositories(child) })
		tasks.Go(func() { w.controller.retain(child) })
		defer func() { stop(); tasks.Wait() }()
	}
	defer w.lastPoll.Store(nil)
	for ctx.Err() == nil {
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := process(step, w.pool)
		cancel()
		wait := 500 * time.Millisecond
		if err == nil || errors.Is(err, pgx.ErrNoRows) {
			now := time.Now()
			w.lastPoll.Store(&now)
			if err == nil {
				continue
			}
		} else {
			w.lastPoll.Store(nil)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			slog.Warn("build worker poll failed; retrying")
			wait = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return ctx.Err()
}
