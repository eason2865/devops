package projects

import (
	"errors"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"devops/internal/api"
)

type member struct {
	ID          int64    `json:"id,string"`
	PrincipalID int64    `json:"principal_id,string"`
	DisplayName string   `json:"display_name"`
	Roles       []string `json:"roles"`
	Version     int64    `json:"version,string"`
}

func access(r *http.Request, tx pgx.Tx, a api.Actor, manage bool) (int64, error) {
	id := positive(r.PathValue("id"))
	ctx := r.Context()
	missing := api.Fail(404, "not_found", "项目不存在或不可见")
	if id == 0 {
		return 0, missing
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		// Serialize membership changes before re-reading the actor's current roles.
		var locked int64
		err := tx.QueryRow(ctx, `SELECT id FROM project WHERE id=$1 AND EXISTS
			(SELECT 1 FROM member WHERE project_id=$1 AND principal_id=$2)
			FOR NO KEY UPDATE`, id, a.ID).Scan(&locked)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, missing
		}
		if err != nil {
			return 0, err
		}
	}
	var roles []string
	err := tx.QueryRow(ctx, `SELECT roles FROM member WHERE project_id=$1 AND principal_id=$2 FOR SHARE`, id, a.ID).Scan(&roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, missing
	}
	if err != nil {
		return 0, err
	}
	if manage && !slices.Contains(roles, maintainer) {
		return 0, api.Fail(403, "forbidden", "仅项目维护者可管理成员")
	}
	return id, nil
}

func listMembers(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, err := access(r, tx, a, false)
	if err != nil {
		return nil, err
	}
	return page(r, tx, 100, func(m member) int64 { return m.ID }, `
		SELECT m.id,m.principal_id,p.display_name,m.roles,m.version
		FROM member m JOIN principal p ON p.id=m.principal_id
		WHERE m.project_id=$3 AND ($1::bigint IS NULL OR m.id<$1)
		ORDER BY m.id DESC LIMIT $2`, id)
}

func validateRoles(roles []string) error {
	invalid := api.Fail(422, "invalid_roles", "请选择有效且不重复的角色")
	if len(roles) == 0 {
		return invalid
	}
	for i, role := range roles {
		switch role {
		case "observer", maintainer, "developer", "tester", "publisher", "approver":
		default:
			return invalid
		}
		if slices.Contains(roles[:i], role) {
			return invalid
		}
	}
	return nil
}

func changeMember(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, err := access(r, tx, a, true)
	if err != nil {
		return nil, err
	}
	var result any
	if r.Method == http.MethodPost {
		result, err = addMember(r, tx, id)
	} else {
		result, err = updateMember(r, tx, id, a)
	}
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `UPDATE project SET auth_epoch=auth_epoch+1 WHERE id=$1`, id)
	return result, err
}

func addMember(r *http.Request, tx pgx.Tx, id int64) (any, error) {
	var in struct {
		PrincipalID string   `json:"principal_id"`
		Roles       []string `json:"roles"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if err := validateRoles(in.Roles); err != nil {
		return nil, err
	}
	m := member{PrincipalID: positive(in.PrincipalID), Roles: in.Roles}
	name, err := activeName(r, tx, m.PrincipalID)
	if err != nil {
		return nil, err
	}
	m.DisplayName = name
	err = tx.QueryRow(r.Context(), `INSERT INTO member(project_id,principal_id,roles) VALUES($1,$2,$3)
		ON CONFLICT(project_id,principal_id) DO NOTHING RETURNING id,version`, id, m.PrincipalID, m.Roles).Scan(&m.ID, &m.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "already_member", "该账号已是项目成员")
	}
	return m, err
}

func expectedVersion(r *http.Request) (int64, error) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return 0, api.Fail(428, "version_required", "请提供成员版本")
	}
	s := values[0]
	if len(values) == 1 && len(s) >= 3 && s[0] == '"' && s[len(s)-1] == '"' {
		if n := positive(s[1 : len(s)-1]); n > 0 {
			return n, nil
		}
	}
	return 0, api.Fail(422, "invalid_version", "成员版本格式无效")
}

func updateMember(r *http.Request, tx pgx.Tx, id int64, a api.Actor) (any, error) {
	ctx := r.Context()
	var m member
	err := tx.QueryRow(ctx, `SELECT id,principal_id,version FROM member WHERE project_id=$1 AND id=$2 FOR UPDATE`,
		id, positive(r.PathValue("member_id"))).Scan(&m.ID, &m.PrincipalID, &m.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "成员不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	// The authenticated, active maintainer remains in place after every mutation.
	if m.PrincipalID == a.ID {
		return nil, api.Fail(403, "self_change", "不能修改或移除本人")
	}
	version, err := expectedVersion(r)
	if err != nil {
		return nil, err
	}
	if version != m.Version {
		return nil, api.Fail(412, "stale_version", "成员已变更，请刷新后重试")
	}
	if r.Method == http.MethodDelete {
		_, err = tx.Exec(ctx, `DELETE FROM member WHERE project_id=$1 AND id=$2`, id, m.ID)
		return nil, err
	}
	var in struct {
		Roles []string `json:"roles"`
	}
	if err = api.Decode(r, &in); err != nil {
		return nil, err
	}
	if err = validateRoles(in.Roles); err != nil {
		return nil, err
	}
	m.Roles = in.Roles
	m.DisplayName, err = activeName(r, tx, m.PrincipalID)
	if err != nil {
		return nil, err
	}
	err = tx.QueryRow(ctx, `UPDATE member SET roles=$3,version=version+1 WHERE project_id=$1 AND id=$2 RETURNING version`,
		id, m.ID, m.Roles).Scan(&m.Version)
	return m, err
}
