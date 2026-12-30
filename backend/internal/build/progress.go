package build

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type progress struct {
	jobKey
	Attempt int    `json:"attempt"`
	Stage   string `json:"stage"`
	Status  string `json:"status"`
}

// Polling is only a hint. Claim always rechecks the job and permissions under lock.
func pending(ctx context.Context, db *pgxpool.Pool) (any, error) {
	rows, err := db.Query(ctx, `SELECT project_id,id FROM build_run
		WHERE `+pendingCriteria+` ORDER BY id LIMIT 20`)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[jobKey])
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items}, nil
}

// Only the first unfinished task on each branch may advance. A stage is a
// barrier, so the next stage cannot start until all its branches succeed.
func (p progress) advance(groups [][]string, plan branchPlan, states map[string]string) error {
	invalid := errors.New("invalid stage transition")
	previous := states[p.Stage]
	if p.Stage == "prepare" {
		if len(states) == 0 && p.Status == "running" || previous == "running" && (p.Status == "succeeded" || p.Status == "failed") {
			states[p.Stage] = p.Status
			return nil
		}
		return invalid
	}
	// Only legacy Jobs may omit the fixed phases.
	if len(plan) > 0 && len(plan) != len(groups) ||
		(len(plan) > 0 || states["prepare"] != "") && states["prepare"] != "succeeded" {
		return invalid
	}
	for g, group := range groups {
		ready, failed, eligible := true, false, false
		for _, branch := range plan.group(g, group) {
			for _, stage := range branch {
				if states[stage] == "succeeded" {
					continue
				}
				ready = false
				eligible = eligible || stage == p.Stage
				failed = failed || states[stage] == "failed" || states[stage] == "canceled"
				break
			}
		}
		if ready {
			continue
		}
		if !eligible {
			return invalid
		}
		if previous == "" && p.Status == "running" && !failed ||
			previous == "running" && (p.Status == "failed" || p.Status == "succeeded" && !failed || p.Status == "canceled" && failed) {
			states[p.Stage] = p.Status
			return nil
		}
		return invalid
	}
	if p.Stage == "archive" && states["prepare"] == "succeeded" &&
		(previous == "" && p.Status == "running" || previous == "running" && p.Status == "failed") {
		states[p.Stage] = p.Status
		return nil
	}
	return invalid
}

func (p progress) report(ctx context.Context, db *pgxpool.Pool) error {
	return p.reportResults(ctx, db, nil, nil)
}

func (p progress) reportResults(ctx context.Context, db *pgxpool.Pool, tests *taskTestReport, coverage *coverageReport) error {
	if p.Attempt <= 0 || p.Stage == "" || p.Status == "" {
		return errors.New("missing stage or attempt")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var stages []string
		var groups [][]string
		var branches branchPlan
		var statuses map[string]string
		var author int64
		var rerun, temporary bool
		var minimum *int64
		err := tx.QueryRow(ctx, `SELECT stages,stage_groups,stage_branches,stage_status,created_by,rerun_of IS NOT NULL,runtime_sources IS NOT NULL,
			(task_options->$4::text->>'min_coverage')::bigint FROM build_run
			WHERE project_id=$1 AND id=$2 AND status='running' AND attempt=$3
			AND template_ref IN `+supportedTemplatesSQL+` AND lease_until>clock_timestamp()
			FOR UPDATE`, p.Project, p.Run, p.Attempt, p.Stage).Scan(&stages, &groups, &branches, &statuses, &author, &rerun, &temporary, &minimum)
		if err != nil {
			return err
		}
		access, err := membership(ctx, tx, p.Project, author)
		if err != nil {
			return err
		}
		if !access.canExecute(rerun, temporary) {
			return errors.New("developer access revoked")
		}
		if len(groups) == 0 {
			groups = serial(stages)
		}
		if err = p.advance(groups, branches, statuses); err != nil {
			return err
		}
		// A stale callback or expired lease must roll back every result.
		if err := coverage.record(ctx, tx, p, minimum); err != nil {
			return err
		}
		if tests != nil {
			if err := tests.save(ctx, tx, p); err != nil {
				return err
			}
		}
		tag, err := tx.Exec(ctx, "UPDATE build_run SET stage_status=$2 WHERE id=$1 AND lease_until>clock_timestamp()", p.Run, statuses)
		if err == nil && tag.RowsAffected() != 1 {
			return errors.New("runner lease expired")
		}
		return err
	})
}
