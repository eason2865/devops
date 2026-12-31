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

// Require checks all permissions against one role snapshot, including replays.
func Require(r *http.Request, tx pgx.Tx, a Actor, permission string, additional ...string) error {
	_, _, err := requireProject(r, tx, a, permission, additional...)
	return err
}

func requireProject(r *http.Request, tx pgx.Tx, a Actor, permission string, additional ...string) (int64, []string, error) {
	project, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || project < 1 {
		return 0, nil, Fail(404, "not_found", "项目不存在或不可见")
	}
	permissions, err := ProjectGrants(r.Context(), tx, project, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return 0, nil, err
	}
	for _, required := range append([]string{permission}, additional...) {
		if !slices.Contains(permissions, required) {
			return 0, nil, Fail(403, "forbidden", "操作权限已变更")
		}
	}
	return project, permissions, nil
}

// CIWriteAccess checks a definition write or its replay. A new pipeline
// starts with project grants, independently of any template it was copied from.
func CIWriteAccess(r *http.Request, tx pgx.Tx, a Actor) (int64, []string, error) {
	if r.Method == http.MethodPost {
		return requireProject(r, tx, a, "pipeline.view", "pipeline.edit")
	}
	// Read both grants and the list after waiting for a concurrent policy
	// change. Take this lock before the binding and configuration locks.
	if _, err := tx.Exec(r.Context(), "SELECT lock_ci_edit_access($1)", r.PathValue("id")); err != nil {
		return 0, nil, err
	}
	id, permissions, err := requireProject(r, tx, a, "pipeline.view", "pipeline.edit")
	if err != nil {
		return 0, nil, err
	}
	// Only the default route has no pipeline_id. Archived IDs must remain
	// addressable for retries after a lost archive response.
	var allowed bool
	err = tx.QueryRow(r.Context(), "SELECT ci_edit_allowed($1,nullif($2,'')::bigint,$3)",
		id, r.PathValue("pipeline_id"), a.ID).Scan(&allowed)
	if err != nil {
		return 0, nil, err
	}
	if !allowed {
		return 0, nil, Fail(403, "ci_edit_forbidden", "当前账号不在此流水线的编辑名单中")
	}
	return id, permissions, nil
}

// LockCIRun must precede role and policy reads. A role may have changed
// while waiting for a concurrent policy edit to commit.
func LockCIRun(r *http.Request, tx pgx.Tx) error {
	_, err := tx.Exec(r.Context(), "SELECT lock_ci_run_access($1)", r.PathValue("id"))
	return err
}

// RequireCIRun checks the pipeline restriction under LockCIRun. Project
// grants and source-specific checks still apply to every admission.
func RequireCIRun(r *http.Request, tx pgx.Tx, a Actor, pipeline string) error {
	ctx, project := r.Context(), r.PathValue("id")
	var allowed bool
	if err := tx.QueryRow(ctx, "SELECT ci_run_allowed($1,nullif($2,'default')::bigint,$3)", project, pipeline, a.ID).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return Fail(403, "ci_run_forbidden", "当前账号不在此流水线的运行名单中")
	}
	return nil
}

func requireRunReplay(r *http.Request, tx pgx.Tx, a Actor, id string) error {
	var ci string
	var temporary bool
	err := tx.QueryRow(r.Context(), `SELECT coalesce(pipeline_id::text,'default'),runtime_sources IS NOT NULL
 FROM build_run WHERE project_id=$1 AND id=$2 AND created_by=$3`, r.PathValue("id"), id, a.ID).Scan(&ci, &temporary)
	if errors.Is(err, pgx.ErrNoRows) {
		return Fail(404, "not_found", "运行不存在或不可见")
	}
	if err != nil {
		return err
	}
	if temporary {
		if err := Require(r, tx, a, "project.manage", "pipeline.view", "pipeline.run"); err != nil {
			return err
		}
	}
	return RequireCIRun(r, tx, a, ci)
}
