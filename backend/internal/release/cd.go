package release

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type cdPipeline struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	Version            string `json:"version"`
	Enabled            bool   `json:"enabled"`
	EnvironmentID      string `json:"environment_id"`
	EnvironmentName    string `json:"environment_name"`
	EnvironmentVersion string `json:"environment_version"`
	Target             string `json:"target"`
	Ready              bool   `json:"ready"`
}

const cdFields = `SELECT c.id::text,c.name,c.version::text,c.enabled,
    c.environment_id::text,e.name,e.version::text,e.target,
    c.enabled AND res.enabled AND e.enabled
    FROM cd_pipeline c JOIN project_environment e ON e.project_id=c.project_id AND e.id=c.environment_id
    JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
    WHERE c.project_id=$1`

func positiveID(s string) bool {
	id, e := strconv.ParseInt(s, 10, 64)
	return e == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

func cdList(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	grants, err := api.ProjectGrants(r.Context(), tx, project, actor.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(grants, "release.view") && !slices.Contains(grants, "release.create") && !slices.Contains(grants, "deployments.view") {
		return nil, api.Fail(403, "forbidden", "操作权限已变更")
	}
	rows, err := tx.Query(r.Context(), cdFields+" ORDER BY c.id", project)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cdPipeline])
	return api.Page(items, ""), err
}

func cdSave(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	for _, perm := range []string{"pipeline.edit", "release.view"} {
		if err := api.Require(r, tx, actor, perm); err != nil {
			return nil, err
		}
	}
	var in struct {
		Name        string `json:"name"`
		Environment string `json:"environment_id"`
		Enabled     *bool  `json:"enabled"`
		Version     string `json:"version"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	create := r.Method == http.MethodPost
	if in.Name == "" || strings.EqualFold(in.Name, "Default") || utf8.RuneCountInString(in.Name) > 64 ||
		strings.IndexFunc(in.Name, unicode.IsControl) >= 0 || in.Enabled == nil || !positiveID(in.Environment) ||
		create && in.Version != "" || !create && !positiveID(in.Version) {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx := r.Context()
	// Inventory edits lock the same project first. Keep a consistent order
	// when checking resources and the per-project CD limit.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", project); err != nil {
		return nil, err
	}
	var enabled bool
	err := tx.QueryRow(ctx, `SELECT e.enabled AND res.enabled FROM project_environment e
        JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id WHERE e.project_id=$1 AND e.id=$2 FOR SHARE OF e,res`, project, in.Environment).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && *in.Enabled && !enabled {
		return nil, delivery.Changed()
	}
	if err != nil {
		return nil, err
	}
	var id int64
	if create {
		err = tx.QueryRow(ctx, `INSERT INTO cd_pipeline(project_id,name,environment_id,enabled)
            SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM cd_pipeline WHERE project_id=$1)<64
            RETURNING id`, project, in.Name, in.Environment, *in.Enabled).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(409, "cd_limit", "每个项目最多 64 条发布流水线")
		}
	} else {
		err = tx.QueryRow(ctx, `UPDATE cd_pipeline SET name=$2,environment_id=$3,enabled=$4,
            version=version+1 WHERE project_id=$1 AND id=$5 AND version=$6
            RETURNING id`, project, in.Name, in.Environment, *in.Enabled, r.PathValue("cd_id"), in.Version).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, delivery.Changed()
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, api.Fail(409, "cd_name_taken", "发布流水线名称已存在")
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, cdFields+" AND c.id=$2", project, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[cdPipeline])
}

// The artifact gate independently validates the build in this project.
// Only the CD and environment determine the deployment destination.
func resolveCD(r *http.Request, tx pgx.Tx, target, cd, version, environmentVersion string) (delivery.Snapshot, error) {
	var s delivery.Snapshot
	project := r.PathValue("id")
	if cd == "" || cd == "default" {
		if version != "" && version != "0" || environmentVersion != "" && environmentVersion != "0" {
			return s, delivery.Changed()
		}
		return delivery.Snapshot{CDID: "default", CDName: "Default", CDVersion: "0", EnvironmentVersion: "0"}, nil
	}
	if !positiveID(cd) || !positiveID(version) || !positiveID(environmentVersion) {
		return s, api.Fail(422, "invalid_release", "请检查构建、目标环境和发布理由")
	}
	err := tx.QueryRow(r.Context(), `SELECT c.id::text,c.name,c.version::text,e.id::text,e.name,e.version::text
        FROM cd_pipeline c JOIN project_environment e ON e.project_id=c.project_id AND e.id=c.environment_id
        JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
        WHERE c.project_id=$1 AND c.id=$2 AND c.version=$3 AND c.enabled
            AND res.enabled AND e.enabled AND e.version=$4 AND e.target=$5
        FOR SHARE OF c,e,res`, project, cd, version, environmentVersion, target).
		Scan(&s.CDID, &s.CDName, &s.CDVersion, &s.EnvironmentID, &s.EnvironmentName, &s.EnvironmentVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, delivery.Changed()
	}
	return s, err
}
