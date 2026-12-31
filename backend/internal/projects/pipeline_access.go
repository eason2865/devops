package projects

import (
	"errors"
	"net/http"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The SQL identifiers are fixed at route registration. No part of the
// request selects a table or a candidate function.
type pipelineScope struct {
	kind, key, source, column, view string
}

type pipelineList struct {
	pipelineScope
	table, directory, action string
}

func registerPipelineAccess(m *http.ServeMux) {
	ci := pipelineScope{kind: "ci", key: "ci", source: "named_pipeline", column: "pipeline_id", view: "pipeline.view"}
	cd := pipelineScope{kind: "cd", key: "cd_id", source: "cd_pipeline", column: "cd_id", view: "release.view"}
	run := pipelineList{ci, "ci_run_policy", "ci_run_members", "运行"}
	edit := pipelineList{ci, "ci_edit_policy", "ci_edit_members", "编辑"}
	api.Handle(m, "GET /api/projects/{id}/ci_candidates", run.candidates)
	api.Handle(m, "GET /api/projects/{id}/ci_access/{ci}", run.access)
	api.Handle(m, "PATCH /api/projects/{id}/ci_access/{ci}", run.access)
	api.Handle(m, "GET /api/projects/{id}/ci_edit_candidates", edit.candidates)
	api.Handle(m, "GET /api/projects/{id}/ci_edit_access/{ci}", edit.access)
	api.Handle(m, "PATCH /api/projects/{id}/ci_edit_access/{ci}", edit.access)

	editor := pipelineList{cd, "cd_edit_policy", "cd_edit_members", "编辑"}
	requester := pipelineList{cd, "cd_request_policy", "cd_request_members", "申请"}
	api.Handle(m, "GET /api/projects/{id}/cd_edit_candidates", editor.candidates)
	api.Handle(m, "GET /api/projects/{id}/cd_edit_access/{cd_id}", editor.access)
	api.Handle(m, "PATCH /api/projects/{id}/cd_edit_access/{cd_id}", editor.access)
	api.Handle(m, "GET /api/projects/{id}/cd_request_candidates", requester.candidates)
	api.Handle(m, "GET /api/projects/{id}/cd_request_access/{cd_id}", requester.access)
	api.Handle(m, "PATCH /api/projects/{id}/cd_request_access/{cd_id}", requester.access)
}

type pipelineMember struct {
	ID       int64  `json:"id,string"`
	Name     string `json:"display_name"`
	Eligible bool   `json:"eligible"`
}

func (list pipelineList) candidates(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	q, err := directoryQuery(r, tx, actor, list.view)
	if err != nil {
		return nil, err
	}
	return page(r, tx, 100, func(c pipelineMember) int64 { return c.ID },
		"SELECT * FROM (SELECT * FROM "+list.directory+"($3) WHERE eligible) candidates"+directoryFilter, positive(r.PathValue("id")), q)
}

type pipelinePolicy struct {
	Version int64            `json:"version,string"`
	Members []pipelineMember `json:"members"`
}

func (list pipelineList) access(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	ctx, project := r.Context(), positive(r.PathValue("id"))
	if r.Method == http.MethodPatch {
		// Read grants after the wait, so revoked editors cannot save drafts.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($2::text::regclass::oid::int,hashint8($1))`, project, list.table); err != nil {
			return nil, err
		}
	}
	if err := api.Require(r, tx, actor, "project.manage", list.view); err != nil {
		return nil, err
	}
	var pipeline *int64
	if key := r.PathValue(list.key); list.kind != "ci" || key != "default" {
		id := positive(key)
		if id == 0 {
			return nil, api.Fail(400, "invalid_id", "资源编号格式无效")
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM "+list.source+" WHERE project_id=$1 AND id=$2)", project, id).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, api.Fail(404, "not_found", "流水线不存在或不可见")
		}
		pipeline = &id
	}
	if r.Method == http.MethodPatch {
		if err := list.save(r, tx, project, pipeline); err != nil {
			return nil, err
		}
	}
	// Left joins deliberately preserve deleted members as inactive entries.
	// Silently dropping the last entry would turn a closed list into open access.
	policy := pipelinePolicy{Members: []pipelineMember{}}
	rows, err := tx.Query(ctx, `SELECT a.version,entry.id,coalesce(c.display_name,''),coalesce(c.eligible,false)
        FROM `+list.table+` a LEFT JOIN LATERAL unnest(a.member_ids) WITH ORDINALITY AS entry(id,position) ON true
        LEFT JOIN `+list.directory+`($1) c ON c.id=entry.id
        WHERE a.project_id=$1 AND a.`+list.column+` IS NOT DISTINCT FROM $2 ORDER BY entry.position`, project, pipeline)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id *int64
		var item pipelineMember
		if err = rows.Scan(&policy.Version, &id, &item.Name, &item.Eligible); err != nil {
			return nil, err
		}
		if id != nil {
			item.ID = *id
			policy.Members = append(policy.Members, item)
		}
	}
	return policy, rows.Err()
}

func (list pipelineList) save(r *http.Request, tx pgx.Tx, project int64, pipeline *int64) error {
	var input struct {
		Version string   `json:"version"`
		IDs     []string `json:"member_ids"`
	}
	if err := api.Decode(r, &input); err != nil {
		return err
	}
	invalid := api.Fail(422, "invalid_"+list.kind+"_members", "请检查"+list.action+"成员的项目权限或重新选择")
	version := positive(input.Version)
	if input.IDs == nil || version == 0 && input.Version != "0" {
		return invalid
	}
	ids, err := memberIDs(input.IDs, invalid)
	if err != nil {
		return err
	}
	ctx := r.Context()
	conflict := api.Fail(409, list.kind+"_access_changed", list.action+"权限已变更，请刷新后重试")
	if len(ids) > 0 {
		// A concurrent account or role edit can hold a conflicting lock.
		// Fail without waiting while holding the policy lock.
		for _, query := range []string{
			`SELECT m.id FROM member m JOIN principal p ON m.principal_id=p.id
            WHERE m.project_id=$1 AND m.id=ANY($2) ORDER BY p.id FOR SHARE OF p,m NOWAIT`,
			`SELECT code FROM policy_role WHERE code IN
            (SELECT unnest(roles) FROM member WHERE project_id=$1 AND id=ANY($2)) ORDER BY code FOR SHARE NOWAIT`,
		} {
			if _, err = tx.Exec(ctx, query, project, ids); err != nil {
				var pg *pgconn.PgError
				if errors.As(err, &pg) && pg.Code == "55P03" {
					return conflict
				}
				return err
			}
		}
		var count int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM "+list.directory+"($1) WHERE id=ANY($2) AND eligible", project, ids).Scan(&count); err != nil {
			return err
		}
		if count != len(ids) {
			return invalid
		}
	}
	var tag pgconn.CommandTag
	if version == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO `+list.table+`(project_id,`+list.column+`,member_ids)
            VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, project, pipeline, ids)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE `+list.table+` SET version=version+1,member_ids=$3
            WHERE project_id=$1 AND `+list.column+` IS NOT DISTINCT FROM $2 AND version=$4`, project, pipeline, ids, version)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return conflict
	}
	return nil
}
