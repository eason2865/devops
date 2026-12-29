package build

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func membership(ctx context.Context, tx pgx.Tx, project, user int64) (bool, error) {
	var developer bool
	err := tx.QueryRow(ctx, `SELECT 'developer'=ANY(m.roles)
        FROM member m JOIN principal p ON p.id=m.principal_id
        WHERE m.project_id=$1 AND p.id=$2 AND p.active FOR SHARE OF m,p`, project, user).Scan(&developer)
	return developer, err
}

type job struct {
	input
	id, project, user int64
	sha               string
	attempt           int
	reason            string
}

// Reclaim only this pure in-memory build. External executors cannot use this
// lease rule because a lost response may conceal an actual external write.
func claim(ctx context.Context, pool *pgxpool.Pool) (job, error) {
	var j job
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE build_run SET status='running',attempt=attempt+1,lease_until=now()+interval '30 seconds'
            WHERE id=(SELECT id FROM build_run WHERE status='pending' OR (status='running' AND lease_until<=now())
                ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1)
            RETURNING id,project_id,created_by,template_ref,source_ref,sha,attempt`).
			Scan(&j.id, &j.project, &j.user, &j.Template, &j.Source, &j.sha, &j.attempt)
		if err != nil {
			return err
		}
		dev, err := membership(ctx, tx, j.project, j.user)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		switch {
		case !dev:
			j.reason = "派发前开发者权限已失效"
		case !j.available(j.sha):
			j.reason = "原始示例源或模板已不可用"
		case j.attempt > 3:
			j.reason = "本地构建连续中断，已停止重试"
		}
		if j.reason != "" {
			_, err = tx.Exec(ctx, "UPDATE build_run SET status='failed',reason=$2,lease_until=NULL WHERE id=$1", j.id, j.reason)
			return err
		}
		return nil
	})
	return j, err
}

func finish(ctx context.Context, pool *pgxpool.Pool, j job, data []byte, reason string) error {
	status, hash := "failed", ""
	if reason == "" {
		status, hash = "succeeded", "sha256:"+digest(data)
	}
	// The database independently checks the digest of the exact stored bytes.
	_, err := pool.Exec(ctx, `UPDATE build_run SET status=$3,artifact=$4,artifact_digest=$5,reason=$6,lease_until=NULL
        WHERE id=$1 AND status='running' AND attempt=$2 AND lease_until>now()`, j.id, j.attempt, status, data, hash, reason)
	return err
}

func process(ctx context.Context, pool *pgxpool.Pool) error {
	j, err := claim(ctx, pool)
	if err != nil || j.reason != "" {
		return err
	}
	data, err := render()
	if err != nil {
		return finish(ctx, pool, j, nil, "站点构建或归档校验失败")
	}
	return finish(ctx, pool, j, data, "")
}

func Work(ctx context.Context, pool *pgxpool.Pool) error {
	for ctx.Err() == nil {
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := process(step, pool)
		cancel()
		if err == nil {
			continue
		}
		wait := 500 * time.Millisecond
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			slog.Warn("local build worker failed; retrying")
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
