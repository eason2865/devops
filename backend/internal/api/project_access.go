package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// Platform access comes only from principal.is_admin. It is not a project role
// and is never persisted as a membership or copied into a custom role.
const AdminRole = "admin"
const AllProjectPermissionsSQL = `(SELECT grants_for(array_agg(code)) FROM policy_role WHERE builtin)`

// ProjectGrants is shared by requests and worker callbacks. The worker has no
// session, so resolve the current principal for every transition. A missing
// member yields NULL, distinct from a member with an empty set of grants.
func ProjectGrants(ctx context.Context, tx pgx.Tx, project, user int64) ([]string, error) {
	var permissions []string
	err := tx.QueryRow(ctx, `SELECT CASE WHEN p.is_admin THEN `+AllProjectPermissionsSQL+`
   ELSE (SELECT grants_for(m.roles) FROM member m
         WHERE m.project_id=$1 AND m.principal_id=p.id FOR SHARE OF m) END
   FROM principal p WHERE p.id=$2 AND p.active
   AND EXISTS (SELECT 1 FROM project WHERE id=$1) FOR SHARE OF p`, project, user).Scan(&permissions)
	if err == nil && permissions == nil {
		return nil, pgx.ErrNoRows
	}
	return permissions, err
}

// Require checks effective permissions again on idempotent replays.
func Require(r *http.Request, tx pgx.Tx, a Actor, permission string) error {
	project, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || project < 1 {
		return Fail(404, "not_found", "项目不存在或不可见")
	}
	permissions, err := ProjectGrants(r.Context(), tx, project, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return err
	}
	if !slices.Contains(permissions, permission) {
		return Fail(403, "forbidden", "操作权限已变更")
	}
	return nil
}
