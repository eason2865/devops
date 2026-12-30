// Package deployments stores runner reports for Kubernetes releases and rollbacks.
package deployments

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/quality"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/deployments", list)
	api.Handle(m, "POST /api/projects/{id}/deployments", create)
}

type input struct {
	Release string `json:"release_id"`
	Action  string `json:"action"`
	Status  string `json:"status"`
	Target  string `json:"target"`
	Image   string `json:"image"`
	Detail  string `json:"detail"`
}

type record struct {
	quality.PipelineSnapshot
	delivery.Snapshot
	ID        int64     `json:"id,string"`
	ReleaseID int64     `json:"release_id,string"`
	RunID     int64     `json:"run_id,string,omitempty"`
	Digest    string    `json:"artifact_digest"`
	Action    string    `json:"action"`
	Status    string    `json:"status"`
	Target    string    `json:"target"`
	Image     string    `json:"image,omitempty"`
	Detail    string    `json:"detail"`
	CreatedBy int64     `json:"created_by,string"`
	CreatedAt time.Time `json:"created_at"`
}

const fields = `id,release_id,coalesce(run_id,0),artifact_digest,action,status,target,
	coalesce((SELECT p.image FROM release_plan p WHERE p.id=deployment_record.release_id
		AND p.project_id=deployment_record.project_id),''),detail,created_by,created_at,
    coalesce((SELECT ` + quality.PipelineSQL + ` FROM build_run b WHERE b.project_id=deployment_record.project_id AND b.id=deployment_record.run_id),'{}'::jsonb),
    (SELECT ` + delivery.SnapshotSQL + ` FROM release_plan WHERE project_id=deployment_record.project_id AND id=deployment_record.release_id)`

func scanRecord(row pgx.CollectableRow) (record, error) {
	var x record
	err := row.Scan(&x.ID, &x.ReleaseID, &x.RunID, &x.Digest, &x.Action, &x.Status, &x.Target, &x.Image, &x.Detail, &x.CreatedBy, &x.CreatedAt, &x.PipelineSnapshot, &x.Snapshot)
	return x, err
}

func positive(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

func list(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.Require(r, tx, actor, "deployments.view"); err != nil {
		return nil, err
	}
	var before *int64
	if values, ok := r.URL.Query()["cursor"]; ok {
		id, valid := positive(values[0])
		if !valid || len(values) != 1 {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		before = &id
	}
	cd, err := quality.LineFilter(r, "cd_id")
	if err != nil {
		return nil, err
	}
	ci, err := quality.LineFilter(r, "pipeline_id")
	if err != nil {
		return nil, err
	}
	const size = 20
	rows, err := tx.Query(r.Context(), "SELECT "+fields+` FROM deployment_record
		WHERE project_id=$1 AND ($2::bigint IS NULL OR id<$2)
		AND ($4='' OR EXISTS(SELECT 1 FROM release_plan p WHERE p.project_id=deployment_record.project_id AND p.id=deployment_record.release_id AND coalesce(p.cd_id::text,'default')=$4))
        AND ($5='' OR EXISTS(SELECT 1 FROM build_run b WHERE b.project_id=deployment_record.project_id AND b.id=deployment_record.run_id AND coalesce(b.pipeline_id::text,'default')=$5))
        ORDER BY id DESC LIMIT $3`, r.PathValue("id"), before, size+1, cd, ci)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, scanRecord)
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > size {
		items = items[:size]
		next = strconv.FormatInt(items[size-1].ID, 10)
	}
	for i := range items {
		items[i].CreatedAt = items[i].CreatedAt.UTC()
	}
	return api.Page(items, next), nil
}

func create(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.Require(r, tx, actor, "deployments.report"); err != nil {
		return nil, err
	}
	var in input
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Detail = strings.TrimSpace(in.Detail)
	id, valid := positive(in.Release)
	if !valid || (in.Action != "deploy" && in.Action != "rollback") ||
		(in.Status != "succeeded" && in.Status != "failed") ||
		(in.Target != "devops" && in.Target != "site" && in.Target != "production") ||
		(in.Target == "production") != (in.Image != "") || strings.ContainsRune(in.Image, 0) ||
		in.Detail == "" || utf8.RuneCountInString(in.Detail) > 500 || strings.ContainsRune(in.Detail, 0) {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	// Derive the project, build and digest from the approved release, never from the reporter.
	project := r.PathValue("id")
	// A lost response may be retried after request_key has expired. An existing
	// report is immutable, even if the gate has changed in the meantime.
	key := r.Header.Get("Idempotency-Key")
	rows, err := tx.Query(r.Context(), "SELECT "+fields+" FROM deployment_record WHERE project_id=$1 AND operation_key=$2", project, key)
	if err != nil {
		return nil, err
	}
	previous, err := pgx.CollectOneRow(rows, scanRecord)
	if err == nil {
		if previous.CreatedBy != actor.ID || previous.ReleaseID != id || previous.Action != in.Action || previous.Status != in.Status || previous.Target != in.Target || previous.Image != in.Image || previous.Detail != in.Detail {
			return nil, api.Fail(409, "idempotency_conflict", "同一请求键的内容已改变")
		}
		previous.CreatedAt = previous.CreatedAt.UTC()
		return previous, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	var run, permit *int64
	var digest string
	err = tx.QueryRow(r.Context(), `SELECT p.run_id,p.artifact_digest,p.permit_id
		FROM release_plan p LEFT JOIN build_run b ON b.project_id=p.project_id AND b.id=p.run_id
		WHERE p.project_id=$1 AND p.id=$2 AND p.status='approved'
			AND (p.permit_id IS NOT NULL OR (b.status='succeeded' AND b.artifact_digest=p.artifact_digest))
			AND ((p.target='staging' AND (($3='devops' AND b.template_ref='local-stack@1')
				OR ($3='site' AND b.template_ref='local-site@1')))
				OR (p.target='production' AND $3='production' AND p.image=$4))`,
		project, id, in.Target, in.Image).Scan(&run, &digest, &permit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "未找到与部署目标匹配的已批准制品")
	}
	if err != nil {
		return nil, err
	}
	// A failed check must not suppress failure reports or block recovery.
	if in.Action == "deploy" && in.Status == "succeeded" {
		if err := delivery.RequireCurrent(r.Context(), tx, project, in.Release); err != nil {
			return nil, err
		}
		if permit != nil {
			if err := delivery.RequirePermit(r.Context(), tx, project, *permit); err != nil {
				return nil, err
			}
		} else if _, err := quality.RequirePassed(r.Context(), tx, project, *run, digest); err != nil {
			return nil, err
		}
	}
	rows, err = tx.Query(r.Context(), `INSERT INTO deployment_record
		(project_id,release_id,run_id,artifact_digest,action,status,target,detail,created_by,operation_key,permit_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT DO NOTHING RETURNING `+fields,
		project, id, run, digest, in.Action, in.Status, in.Target, in.Detail, actor.ID, key, permit)
	if err != nil {
		return nil, err
	}
	item, err := pgx.CollectOneRow(rows, scanRecord)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "idempotency_conflict", "同一请求键的内容已改变")
	}
	if err != nil {
		return nil, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	return item, nil
}
