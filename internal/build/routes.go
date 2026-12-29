package build

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"devops/internal/api"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/runs", list)
	api.Handle(m, "POST /api/projects/{id}/runs", create)
	api.Handle(m, "GET /api/projects/{id}/build_options", options)
	api.Handle(m, "POST /api/projects/{id}/runs/{run_id}/cancel", action(false))
	api.Handle(m, "POST /api/projects/{id}/runs/{run_id}/rerun", action(true))
}

type input struct {
	Template string `json:"template_ref"`
	Source   string `json:"source_ref"`
}

type run struct {
	input
	ID        string `json:"id"`
	Status    string `json:"status"`
	SHA       string `json:"sha"`
	Digest    string `json:"artifact_digest"`
	Reason    string `json:"reason"`
	Created   string `json:"created_at"`
	RerunOf   string `json:"rerun_of"`
	CanCancel bool   `json:"can_cancel"`
	CanRerun  bool   `json:"can_rerun"`
	author    int64
}

const columns = "id::text, status, template_ref, source_ref, sha, artifact_digest, coalesce(nullif(reason,''),rerun_reason), created_at, coalesce(rerun_of::text,''), created_by"

func (in input) available(sha string) bool {
	return in.Source == sourceRef && in.Template == templateRef && sha == digest([]byte(source))
}

func readRun(row pgx.Row, user int64, developer bool) (run, error) {
	var x run
	var at time.Time
	err := row.Scan(&x.ID, &x.Status, &x.Template, &x.Source, &x.SHA, &x.Digest, &x.Reason, &at, &x.RerunOf, &x.author)
	x.CanCancel = developer && user == x.author && (x.Status == "pending" || x.Status == "running")
	x.CanRerun = developer && (x.Status == "succeeded" || x.Status == "failed" || x.Status == "canceled") && x.available(x.SHA)
	x.Created = at.UTC().Format(time.RFC3339Nano)
	return x, err
}

func authorize(r *http.Request, tx pgx.Tx, a api.Actor) (int64, bool, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, false, api.Fail(400, "invalid_project", "项目编号无效")
	}
	dev, err := membership(r.Context(), tx, id, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return 0, false, err
	}
	if r.Method == http.MethodPost && !dev {
		return 0, false, api.Fail(403, "forbidden", "需要项目开发者角色")
	}
	return id, dev, nil
}

func options(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if _, _, err := authorize(r, tx, a); err != nil {
		return nil, err
	}
	return map[string]any{
		"templates": []map[string]string{{"ref": templateRef, "name": "静态站点构建与 ZIP 校验"}},
		"sources":   []map[string]string{{"ref": sourceRef, "name": "内置示例站点 · main", "sha": digest([]byte(source))}},
	}, nil
}

func create(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, dev, err := authorize(r, tx, a)
	if err != nil {
		return nil, err
	}
	var in input
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Template != templateRef || in.Source != sourceRef {
		return nil, api.Fail(400, "unsupported_build", "仅支持内置模板和示例仓库")
	}
	return readRun(tx.QueryRow(r.Context(), `INSERT INTO build_run(project_id,created_by,template_ref,source_ref,sha)
        VALUES($1,$2,$3,$4,$5) RETURNING `+columns, id, a.ID, in.Template, in.Source, digest([]byte(source))), a.ID, dev)
}

func list(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, dev, err := authorize(r, tx, a)
	if err != nil {
		return nil, err
	}
	limit := 20
	if s := r.URL.Query().Get("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 1 || limit > 100 {
			return nil, api.Fail(400, "invalid_limit", "每页数量须为 1 到 100")
		}
	}
	query := "SELECT " + columns + " FROM build_run WHERE project_id=$1"
	args := []any{id, limit + 1}
	if s := r.URL.Query().Get("cursor"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		query += " AND (created_at,id)<(SELECT created_at,id FROM build_run WHERE project_id=$1 AND id=$3)"
		args = append(args, n)
	}
	rows, err := tx.Query(r.Context(), query+" ORDER BY created_at DESC,id DESC LIMIT $2", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]run, 0, limit)
	next := ""
	for rows.Next() {
		if len(items) == limit {
			next = items[limit-1].ID
			break
		}
		item, err := readRun(rows, a.ID, dev)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return api.Page(items, next), nil
}

// Lock the original row so a concurrent completion and cancellation cannot
// both succeed. Only local, side-effect-free jobs may be canceled this way.
func action(rerun bool) api.Handler {
	return func(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
		id, dev, err := authorize(r, tx, a)
		if err != nil {
			return nil, err
		}
		rid, err := strconv.ParseInt(r.PathValue("run_id"), 10, 64)
		missing := api.Fail(404, "not_found", "运行不存在或不可见")
		if err != nil || rid < 1 {
			return nil, missing
		}
		var in struct {
			Reason string `json:"reason"`
		}
		if err := api.Decode(r, &in); err != nil {
			return nil, err
		}
		reason := strings.TrimSpace(in.Reason)
		if reason == "" || utf8.RuneCountInString(reason) > 500 || strings.ContainsRune(reason, 0) {
			return nil, api.Fail(422, "invalid_reason", "请填写 1 到 500 字的操作原因")
		}
		ctx := r.Context()
		old, err := readRun(tx.QueryRow(ctx, "SELECT "+columns+" FROM build_run WHERE project_id=$1 AND id=$2 FOR UPDATE", id, rid), a.ID, dev)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, missing
		}
		if err != nil {
			return nil, err
		}
		if rerun {
			if !old.CanRerun {
				return nil, api.Fail(409, "cannot_rerun", "运行尚未结束或原始构建输入已不可用")
			}
			return readRun(tx.QueryRow(ctx, `INSERT INTO build_run(project_id,created_by,template_ref,source_ref,sha,rerun_of,rerun_reason)
                VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+columns, id, a.ID, old.Template, old.Source, old.SHA, rid, reason), a.ID, dev)
		}
		if old.author != a.ID {
			return nil, api.Fail(403, "forbidden", "只能取消自己发起的运行")
		}
		if !old.CanCancel {
			return nil, api.Fail(409, "cannot_cancel", "运行已结束，无法取消")
		}
		return readRun(tx.QueryRow(ctx, `UPDATE build_run SET status='canceled',reason=$3,lease_until=NULL
             WHERE project_id=$1 AND id=$2 RETURNING `+columns, id, rid, reason), a.ID, dev)
	}
}
