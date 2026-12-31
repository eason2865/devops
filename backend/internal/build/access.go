package build

import (
	"net/http"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// Per-user hints for the directory, the start dialog and the history.
// Only read policies for pipelines on this page, never their member lists.
type runAccess struct {
	CanRun     bool `json:"can_run"`
	Restricted bool `json:"run_restricted"`
}

type pipelineEntry struct {
	pipeline
	runAccess
}

func runPermissions(r *http.Request, tx pgx.Tx, actor api.Actor, access grants, ids []string) (map[string]runAccess, error) {
	result := make(map[string]runAccess, len(ids))
	canRun := access.canDispatch(false)
	for _, id := range ids {
		result[id] = runAccess{CanRun: canRun}
	}
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := tx.Query(r.Context(), `SELECT coalesce(pipeline_id::text,'default'),ci_run_allowed(project_id,pipeline_id,$2)
 FROM ci_run_policy WHERE project_id=$1 AND cardinality(member_ids)>0
 AND coalesce(pipeline_id,0) IN (SELECT coalesce(nullif(k,'default')::bigint,0) FROM unnest($3::text[]) k)`, r.PathValue("id"), actor.ID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var allowed bool
		if err = rows.Scan(&key, &allowed); err != nil {
			return nil, err
		}
		result[key] = runAccess{CanRun: canRun && allowed, Restricted: true}
	}
	return result, rows.Err()
}

func filterReruns(r *http.Request, tx pgx.Tx, actor api.Actor, access grants, runs []run) error {
	ids := make([]string, 0, len(runs))
	for _, item := range runs {
		if item.CanRerun {
			ids = append(ids, item.PipelineID)
		}
	}
	permits, err := runPermissions(r, tx, actor, access, ids)
	if err != nil {
		return err
	}
	for i := range runs {
		runs[i].CanRerun = runs[i].CanRerun && permits[runs[i].PipelineID].CanRun
	}
	return nil
}
