package projects

import (
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type policyUser struct {
	ID      int64  `json:"id,string"`
	Name    string `json:"display_name"`
	Admin   bool   `json:"is_admin"`
	Active  bool   `json:"active"`
	Managed bool   `json:"managed"`
}
type role struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Builtin     bool     `json:"builtin"`
	Permissions []string `json:"permissions"`
	Version     int64    `json:"version,string"`
}

func registerPolicy(m *http.ServeMux) {
	api.Handle(m, "GET /api/admin/policy", admin(policy))
	api.Handle(m, "POST /api/admin/users", admin(createUser))
	api.Handle(m, "POST /api/admin/users/{user_id}/reset_login", admin(resetLogin))
	api.Handle(m, "PATCH /api/admin/users/{user_id}", admin(toggle))
	api.Handle(m, "POST /api/admin/roles", admin(editRole))
	api.Handle(m, "PATCH /api/admin/roles/{code}", admin(editRole))
	api.Handle(m, "GET /api/projects/{id}/roles", availableRoles)
}
func admin(h api.Handler) api.Handler {
	return func(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
		if !a.Admin {
			return nil, api.Fail(403, "forbidden", "需要平台管理权限")
		}
		return h(r, tx, a)
	}
}

func roleList(r *http.Request, tx pgx.Tx) ([]role, error) {
	rows, err := tx.Query(r.Context(), "SELECT code,name,builtin,permissions,version FROM policy_role ORDER BY builtin DESC,name")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[role])
}
func availableRoles(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if _, err := access(r, tx, a, false); err != nil {
		return nil, err
	}
	roles, err := roleList(r, tx)
	return api.Page(roles, ""), err
}
func policy(r *http.Request, tx pgx.Tx, _ api.Actor) (any, error) {
	roles, err := roleList(r, tx)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), "SELECT id,display_name,is_admin,active,EXISTS(SELECT 1 FROM console_login WHERE principal_id=p.id) FROM principal p ORDER BY id")
	if err != nil {
		return nil, err
	}
	users, err := pgx.CollectRows(rows, pgx.RowToStructByPos[policyUser])
	if err != nil {
		return nil, err
	}
	var perms []string
	if err := tx.QueryRow(r.Context(), "SELECT "+api.AllProjectPermissionsSQL).Scan(&perms); err != nil {
		return nil, err
	}
	// Only the administrative catalog includes this virtual, non-assignable role.
	roles = append([]role{{Code: api.AdminRole, Name: "平台管理员", Builtin: true, Permissions: perms, Version: 1}}, roles...)
	return map[string]any{"users": users, "roles": roles, "permissions": perms, "dependencies": dependencies}, nil
}

// A custom role may delegate membership changes but must never orphan a project.
func ensureMaintainer(r *http.Request, tx pgx.Tx, project int64) error {
	var ok bool
	err := tx.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM member m JOIN principal p ON p.id=m.principal_id
 WHERE m.project_id=$1 AND p.active AND 'maintainer'=ANY(m.roles))`, project).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return api.Fail(409, "last_maintainer", "请先指定另一位有效的项目维护者")
	}
	return nil
}
func toggle(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	var in struct {
		Active *bool `json:"active"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Active == nil {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	ctx := r.Context()
	id := positive(r.PathValue("user_id"))
	if id == a.ID {
		return nil, api.Fail(403, "self_change", "不能修改或移除本人")
	}
	var u policyUser
	// Serialize with member removal and other account suspensions.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(869205)"); err != nil {
		return nil, err
	}
	err := tx.QueryRow(ctx, `UPDATE principal SET active=$2 WHERE id=$1 AND NOT is_admin
 RETURNING id,display_name,is_admin,active,EXISTS(SELECT 1 FROM console_login WHERE principal_id=$1)`, id, *in.Active).Scan(&u.ID, &u.Name, &u.Admin, &u.Active, &u.Managed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "账号不可用")
	}
	if err != nil {
		return nil, err
	}
	if !u.Active {
		rows, err := tx.Query(ctx, `SELECT id FROM project WHERE id IN (SELECT project_id FROM member
 WHERE principal_id=$1 AND 'maintainer'=ANY(roles)) ORDER BY id FOR NO KEY UPDATE`, id)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return nil, err
		}
		for _, pid := range ids {
			if err = ensureMaintainer(r, tx, pid); err != nil {
				return nil, err
			}
		}
		return u, revokeAccess(ctx, tx, id)
	}
	return u, nil
}

var dependencies = map[string][]string{
	"members.manage": {"members.view"},
	"pipeline.edit":  {"pipeline.view"}, "pipeline.run": {"pipeline.view"}, "pipeline.cancel": {"pipeline.view"}, "pipeline.rerun": {"pipeline.run"},
	"artifact.download": {"pipeline.view"}, "checks.run": {"checks.view", "pipeline.view"},
	"release.create": {"release.view", "pipeline.view"}, "release.approve": {"release.view"}, "release.download": {"release.view"},
	"deployments.report": {"deployments.view", "release.download"},
}

func editRole(r *http.Request, tx pgx.Tx, _ api.Actor) (any, error) {
	var in struct {
		Name        string   `json:"name"`
		Permissions []string `json:"permissions"`
		Version     string   `json:"version"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	invalid := api.Fail(422, "invalid_role", "请检查角色名、权限及依赖项")
	in.Name = strings.TrimSpace(in.Name)
	if strings.EqualFold(in.Name, api.AdminRole) || strings.EqualFold(in.Name, "Platform admin") || strings.EqualFold(in.Name, "Platform administrator") || in.Name == "平台管理员" {
		return nil, api.Fail(409, "duplicate_role", "角色名称已存在")
	}
	if in.Name == "" || strings.ContainsRune(in.Name, 0) || utf8.RuneCountInString(in.Name) > 48 || in.Permissions == nil {
		return nil, invalid
	}
	ctx := r.Context()
	var allowed []string
	if err := tx.QueryRow(ctx, "SELECT "+api.AllProjectPermissionsSQL).Scan(&allowed); err != nil {
		return nil, err
	}
	for i, p := range in.Permissions {
		if slices.Contains(in.Permissions[:i], p) || !slices.Contains(allowed, p) {
			return nil, invalid
		}
		for _, dep := range dependencies[p] {
			if !slices.Contains(in.Permissions, dep) {
				return nil, invalid
			}
		}
	}
	const fields = " RETURNING code,name,builtin,permissions,version"
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(869206)"); err != nil {
		return nil, err
	}
	code := r.PathValue("code")
	var duplicate bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM policy_role WHERE lower(name)=lower($1) AND code<>$2)", in.Name, code).Scan(&duplicate); err != nil {
		return nil, err
	}
	if duplicate {
		return nil, api.Fail(409, "duplicate_role", "角色名称已存在")
	}
	var row pgx.Row
	if r.Method == http.MethodPost {
		if in.Version != "" {
			return nil, invalid
		}
		row = tx.QueryRow(ctx, "INSERT INTO policy_role(code,name,permissions) VALUES($1,$2,$3)"+fields, "custom_"+rand.Text(), in.Name, in.Permissions)
	} else {
		version, err := strconv.ParseInt(in.Version, 10, 64)
		if err != nil || version < 1 {
			return nil, invalid
		}
		row = tx.QueryRow(ctx, `UPDATE policy_role SET name=$2,permissions=$3,version=version+1
 WHERE code=$1 AND NOT builtin AND version=$4`+fields, code, in.Name, in.Permissions, version)
	}
	var result role
	err := row.Scan(&result.Code, &result.Name, &result.Builtin, &result.Permissions, &result.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "role_changed", "角色不可编辑或已变更")
	}
	return result, err
}
