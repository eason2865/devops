package build

import (
	"net/http"
	"slices"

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
	CanEdit        bool `json:"can_edit"`
	EditRestricted bool `json:"edit_restricted"`
}

// The directory needs both actions. Build options and run history only
// need execution rights, so those paths never consult the editor list.
func directoryEntries(r *http.Request, tx pgx.Tx, actor api.Actor, access grants, items []pipeline) ([]pipelineEntry, error) {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	rights, err := runPermissions(r, tx, actor, access, ids)
	if err != nil {
		return nil, err
	}
	canEdit := slices.Contains(access, "pipeline.edit")
	page := make([]pipelineEntry, len(items))
	for i, item := range items {
		page[i] = pipelineEntry{pipeline: item, runAccess: rights[item.ID], CanEdit: canEdit}
	}
	if len(items) == 0 {
		return page, nil
	}
	rows, err := tx.Query(r.Context(), `SELECT pos-1,ci_edit_allowed(project_id,pipeline_id,$2)
 FROM unnest($3::text[]) WITH ORDINALITY AS entries(id,pos)
 JOIN ci_edit_policy ON coalesce(pipeline_id,0)=coalesce(nullif(entries.id,'default')::bigint,0)
 WHERE project_id=$1 AND cardinality(member_ids)>0`, r.PathValue("id"), actor.ID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var allowed bool
		if err = rows.Scan(&i, &allowed); err != nil {
			return nil, err
		}
		page[i].CanEdit = canEdit && allowed
		page[i].EditRestricted = true
	}
	return page, rows.Err()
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
