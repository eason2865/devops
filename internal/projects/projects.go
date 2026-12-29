// Package projects manages project visibility and membership.
package projects

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"devops/internal/api"
)

const maintainer = "maintainer"

type project struct {
	ID    int64    `json:"id,string"`
	Slug  string   `json:"slug"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
}

type principal struct {
	ID          int64  `json:"id,string"`
	DisplayName string `json:"display_name"`
}

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects", listProjects)
	api.Handle(m, "GET /api/projects/{id}", getProject)
	api.Handle(m, "POST /api/projects", createProject)
	api.Handle(m, "GET /api/principals", candidates)
	api.Handle(m, "GET /api/projects/{id}/member_candidates", candidates)
	api.Handle(m, "GET /api/projects/{id}/members", listMembers)
	api.Handle(m, "POST /api/projects/{id}/members", changeMember)
	api.Handle(m, "PATCH /api/projects/{id}/members/{member_id}", changeMember)
	api.Handle(m, "DELETE /api/projects/{id}/members/{member_id}", changeMember)
}

func positive(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || s[0] < '1' || s[0] > '9' {
		return 0
	}
	return n
}

// The first two parameters are reserved for the exclusive cursor and lookahead limit.
func page[T any](r *http.Request, tx pgx.Tx, maxLimit int64, key func(T) int64, sql string, args ...any) (any, error) {
	q := r.URL.Query()
	var before *int64
	if q.Has("cursor") {
		n := positive(q.Get("cursor"))
		if n == 0 {
			return nil, api.Fail(422, "invalid_cursor", "分页游标无效")
		}
		before = &n
	}
	limit := int64(20)
	if q.Has("limit") {
		limit = positive(q.Get("limit"))
		if limit == 0 || limit > maxLimit {
			return nil, api.Fail(422, "invalid_limit", "分页条数超出范围")
		}
	}
	rows, err := tx.Query(r.Context(), sql, append([]any{before, limit + 1}, args...)...)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
	if err != nil {
		return nil, err
	}
	var next string
	if int64(len(items)) > limit {
		items = items[:limit]
		next = strconv.FormatInt(key(items[limit-1]), 10)
	}
	return api.Page(items, next), nil
}

func listProjects(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	return page(r, tx, 100, func(p project) int64 { return p.ID }, `
		SELECT p.id,p.slug,p.name,m.roles FROM member m JOIN project p ON p.id=m.project_id
		WHERE m.principal_id=$3 AND ($1::bigint IS NULL OR m.project_id<$1)
		ORDER BY m.project_id DESC LIMIT $2`, a.ID)
}

func getProject(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	var p project
	err := tx.QueryRow(r.Context(), `
		SELECT p.id,p.slug,p.name,m.roles FROM project p JOIN member m ON p.id=m.project_id
		WHERE p.id=$1 AND m.principal_id=$2`, positive(r.PathValue("id")), a.ID).
		Scan(&p.ID, &p.Slug, &p.Name, &p.Roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	return p, err
}

var slugPattern = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func createProject(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if !a.Admin {
		return nil, api.Fail(403, "forbidden", "仅平台管理员可创建项目")
	}
	var in struct {
		Slug       string `json:"slug"`
		Name       string `json:"name"`
		Maintainer string `json:"maintainer_id"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	p := project{Slug: in.Slug, Name: strings.TrimSpace(in.Name), Roles: []string{}}
	if !slugPattern.MatchString(p.Slug) || p.Name == "" || utf8.RuneCountInString(p.Name) > 100 || strings.ContainsRune(p.Name, 0) {
		return nil, api.Fail(422, "invalid_project", "请检查项目标识和名称")
	}
	id := positive(in.Maintainer)
	if id == a.ID {
		return nil, api.Fail(403, "self_change", "不能指定本人为首位维护者")
	}
	if _, err := activeName(r, tx, id); err != nil {
		return nil, err
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO project(slug,name,created_by) VALUES($1,$2,$3)
		ON CONFLICT(slug) DO NOTHING RETURNING id`, p.Slug, p.Name, a.ID).Scan(&p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "slug_taken", "项目标识已存在")
	}
	if err != nil {
		return nil, err
	}
	roles := []string{maintainer}
	if _, err = tx.Exec(r.Context(), `INSERT INTO member(project_id,principal_id,roles) VALUES($1,$2,$3)`, p.ID, id, roles); err != nil {
		return nil, err
	}
	return p, nil
}

func activeName(r *http.Request, tx pgx.Tx, id int64) (string, error) {
	var name string
	err := tx.QueryRow(r.Context(), `SELECT display_name FROM principal WHERE id=$1 AND active FOR SHARE`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", api.Fail(422, "invalid_principal", "请选择有效账号")
	}
	return name, err
}

func candidates(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	var projectID int64
	if r.PathValue("id") != "" {
		var err error
		projectID, err = access(r, tx, a, true)
		if err != nil {
			return nil, err
		}
	} else if !a.Admin {
		return nil, api.Fail(403, "forbidden", "仅平台管理员可查询首位维护者")
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || utf8.RuneCountInString(q) > 100 || strings.ContainsRune(q, 0) {
		return nil, api.Fail(422, "invalid_query", "请输入账号显示名")
	}
	return page(r, tx, 20, func(p principal) int64 { return p.ID }, `
		SELECT id,display_name FROM principal p
		WHERE active AND id<>$5 AND strpos(lower(display_name),lower($3))>0 AND ($1::bigint IS NULL OR id<$1)
		AND NOT EXISTS (SELECT 1 FROM member WHERE project_id=$4 AND principal_id=p.id)
		ORDER BY id DESC LIMIT $2`, q, projectID, a.ID)
}
