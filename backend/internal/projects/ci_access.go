package projects

import (
	"errors"
	"net/http"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type ciMember struct {
	ID       int64  `json:"id,string"`
	Name     string `json:"display_name"`
	Eligible bool   `json:"eligible"`
}

func ciCandidates(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	q, err := directoryQuery(r, tx, actor, "pipeline.view")
	if err != nil {
		return nil, err
	}
	return page(r, tx, 100, func(c ciMember) int64 { return c.ID },
		"SELECT * FROM (SELECT * FROM ci_run_members($3) WHERE eligible) candidates"+directoryFilter, positive(r.PathValue("id")), q)
}

type ciPolicy struct {
	Version int64      `json:"version,string"`
	Members []ciMember `json:"members"`
}

func ciAccess(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	ctx, project := r.Context(), positive(r.PathValue("id"))
	if r.Method == http.MethodPatch {
		// Read grants after the wait, so revoked editors cannot save drafts.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock('ci_run_policy'::regclass::oid::int,hashint8($1))`, project); err != nil {
			return nil, err
		}
	}
	if err := api.Require(r, tx, actor, "project.manage", "pipeline.view"); err != nil {
		return nil, err
	}
	var pipeline *int64
	if key := r.PathValue("ci"); key != "default" {
		id := positive(key)
		if id == 0 {
			return nil, api.Fail(400, "invalid_id", "资源编号格式无效")
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM named_pipeline WHERE project_id=$1 AND id=$2)", project, id).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, api.Fail(404, "not_found", "流水线不存在或不可见")
		}
		pipeline = &id
	}
	if r.Method == http.MethodPatch {
		if err := saveCIList(r, tx, project, pipeline); err != nil {
			return nil, err
		}
	}
	// Left joins deliberately preserve deleted members as inactive entries.
	// Silently dropping the last entry would turn a closed list into open access.
	policy := ciPolicy{Members: []ciMember{}}
	rows, err := tx.Query(ctx, `SELECT a.version,entry.id,coalesce(c.display_name,''),coalesce(c.eligible,false)
        FROM ci_run_policy a LEFT JOIN LATERAL unnest(a.member_ids) WITH ORDINALITY AS entry(id,position) ON true
        LEFT JOIN ci_run_members($1) c ON c.id=entry.id
        WHERE a.project_id=$1 AND a.pipeline_id IS NOT DISTINCT FROM $2 ORDER BY entry.position`, project, pipeline)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id *int64
		var item ciMember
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

func saveCIList(r *http.Request, tx pgx.Tx, project int64, pipeline *int64) error {
	var input struct {
		Version string   `json:"version"`
		IDs     []string `json:"member_ids"`
	}
	if err := api.Decode(r, &input); err != nil {
		return err
	}
	invalid := api.Fail(422, "invalid_ci_members", "请检查运行成员的项目权限或重新选择")
	version := positive(input.Version)
	if input.IDs == nil || version == 0 && input.Version != "0" {
		return invalid
	}
	ids, err := memberIDs(input.IDs, invalid)
	if err != nil {
		return err
	}
	ctx := r.Context()
	conflict := api.Fail(409, "ci_access_changed", "运行权限已变更，请刷新后重试")
	if len(ids) > 0 {
		// A concurrent account or role edit can hold a conflicting lock.
		// Fail without waiting while holding the admission lock.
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
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM ci_run_members($1) WHERE id=ANY($2) AND eligible", project, ids).Scan(&count); err != nil {
			return err
		}
		if count != len(ids) {
			return invalid
		}
	}
	var tag pgconn.CommandTag
	if version == 0 {
		tag, err = tx.Exec(ctx, `INSERT INTO ci_run_policy(project_id,pipeline_id,member_ids)
            VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, project, pipeline, ids)
	} else {
		tag, err = tx.Exec(ctx, `UPDATE ci_run_policy SET version=version+1,member_ids=$3
            WHERE project_id=$1 AND pipeline_id IS NOT DISTINCT FROM $2 AND version=$4`, project, pipeline, ids, version)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return conflict
	}
	return nil
}
