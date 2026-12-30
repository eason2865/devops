package build

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func registerRepositories(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/repositories", repositories)
	api.Handle(m, "POST /api/projects/{id}/repositories", repositories)
	api.Handle(m, "PATCH /api/projects/{id}/repositories/{repository_id}", repositories)
	api.Handle(m, "DELETE /api/projects/{id}/repositories/{repository_id}", repositories)
	api.Handle(m, "POST /api/projects/{id}/repositories/{repository_id}/probe", repositories)
	api.Handle(m, "POST /api/projects/{id}/repositories/{repository_id}/sync", repositories)
}

type remoteRef struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}
type repository struct {
	ID        int64       `json:"id,string"`
	Name      string      `json:"name"`
	URL       string      `json:"url"`
	Kind      string      `json:"kind"`
	Enabled   bool        `json:"enabled"`
	Version   int64       `json:"version,string"`
	Active    bool        `json:"active"`
	Ref       string      `json:"ref"`
	Commit    string      `json:"commit"`
	State     string      `json:"state"`
	Operation string      `json:"operation"`
	Error     string      `json:"error"`
	RefCount  int         `json:"ref_count"`
	Refs      []remoteRef `json:"refs"`
}

const repositoryColumns = `SELECT r.id,r.name,r.url,r.kind,r.enabled,r.version,
 s.repository_id IS NOT NULL,coalesce(s.source_ref,''),coalesce(s.git_commit,''),
 r.state,r.operation,r.error,jsonb_array_length(r.refs),`
const repositoryJoin = ` FROM project_repository r LEFT JOIN local_source s
 ON s.project_id=r.project_id AND s.repository_id=r.id WHERE r.project_id=$1`

const repositoryFields = repositoryColumns + "r.refs" + repositoryJoin

var remoteURL = regexp.MustCompile(`^https://[a-z0-9][a-z0-9.-]*[a-z0-9](/[a-zA-Z0-9_-][a-zA-Z0-9._-]*){2,}$`)

func repositories(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	ctx := r.Context()
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if r.Method == "GET" {
		g, err := api.ProjectGrants(ctx, tx, project, actor.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(404, "not_found", "项目不存在或不可见")
		}
		if err != nil {
			return nil, err
		}
		if !slices.Contains(g, "project.manage") && !slices.Contains(g, "pipeline.view") {
			return nil, api.Fail(403, "forbidden", "没有仓库查看权限")
		}
		q := r.URL.Query()
		if len(q["summary"]) > 1 || q.Has("summary") && q.Get("summary") != "true" && q.Get("summary") != "false" || len(q["repository_id"]) > 1 || q.Has("repository_id") && !validNumber(q.Get("repository_id"), 1) {
			return nil, api.Fail(400, "invalid_query", "请检查仓库筛选条件")
		}
		query := repositoryFields
		if q.Get("summary") == "true" {
			query = repositoryColumns + "'[]'::jsonb" + repositoryJoin
		}
		args := []any{project}
		if q.Has("repository_id") {
			query += " AND r.id=$2"
			args = append(args, q.Get("repository_id"))
		}
		rows, err := tx.Query(ctx, query+" ORDER BY r.id", args...)
		if err != nil {
			return nil, err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[repository])
		return map[string]any{"items": items}, err
	}
	if err := api.Require(r, tx, actor, "project.manage"); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -project); err != nil {
		return nil, err
	}
	data, err := changeRepository(r, tx, actor, project)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, api.Fail(409, "repository_conflict", "仓库名称或地址重复，或项目正在同步")
	}
	return data, err
}

func changeRepository(r *http.Request, tx pgx.Tx, actor api.Actor, project int64) (any, error) {
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("repository_id"), 10, 64)
	var old repository
	conflict := api.Fail(409, "repository_changed", "仓库正在同步或已变更，请刷新")
	if id != 0 {
		rows, err := tx.Query(ctx, repositoryFields+" AND r.id=$2 FOR UPDATE OF r", project, id)
		if err != nil {
			return nil, err
		}
		old, err = pgx.CollectOneRow(rows, pgx.RowToStructByPos[repository])
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(404, "not_found", "仓库不存在")
		}
		if err != nil {
			return nil, err
		}
		if old.State == "pending" {
			return nil, conflict
		}
	}
	if r.Method == "DELETE" {
		if r.URL.Query().Get("version") != strconv.FormatInt(old.Version, 10) {
			return nil, conflict
		}
		if old.Active {
			return nil, api.Fail(409, "repository_active", "请先切换当前源码")
		}
		_, err := tx.Exec(ctx, "DELETE FROM project_repository WHERE id=$1 AND project_id=$2", id, project)
		return nil, err
	}
	if id != 0 && r.Method == "POST" {
		var in struct {
			Version int64 `json:"version,string"`
			remoteRef
		}
		if err := api.Decode(r, &in); err != nil {
			return nil, err
		}
		if in.Version != old.Version || !old.Enabled {
			return nil, conflict
		}
		op := "probe"
		if strings.HasSuffix(r.Pattern, "/sync") {
			if !slices.Contains(old.Refs, in.remoteRef) {
				return nil, api.Fail(409, "ref_changed", "请先测试连接并重新选择分支或标签")
			}
			op = "sync"
		} else if in.Ref != "" || in.Commit != "" {
			return nil, api.Fail(422, "invalid_input", "测试连接无需指定提交")
		}
		src, err := current(ctx, tx, project)
		if err != nil {
			return nil, err
		}
		if op == "sync" && len(src.extras) > 0 {
			return nil, api.Fail(409, "extra_sources", "请先在操作机解除多仓绑定")
		}
		_, err = tx.Exec(ctx, `UPDATE project_repository SET operation=$2,state='pending',error='',requested_by=$3,requested_at=now(),
    requested_ref=$4,requested_commit=$5,expected_sha=$6,lease_until=NULL,version=version+1 WHERE id=$1`, id, op, actor.ID, in.Ref, in.Commit, src.sha)
		return map[string]string{"id": strconv.FormatInt(id, 10)}, err
	}
	var in struct {
		Name    string `json:"name"`
		URL     string `json:"url"`
		Kind    string `json:"kind"`
		Enabled *bool  `json:"enabled"`
		Version int64  `json:"version,string"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 64 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 || len(in.URL) > 512 || !remoteURL.MatchString(in.URL) || strings.Contains(in.URL, "..") || in.Enabled == nil || !validSourceKind(in.Kind) {
		return nil, api.Fail(422, "invalid_repository", "请检查仓库名称、HTTPS 地址和构建类型")
	}
	if in.Version != old.Version {
		return nil, conflict
	}
	if id == 0 {
		err := tx.QueryRow(ctx, `INSERT INTO project_repository(project_id,name,url,kind,enabled) SELECT $1,$2,$3,$4,$5
    WHERE (SELECT count(*) FROM project_repository WHERE project_id=$1)<64 RETURNING id`, project, in.Name, in.URL, in.Kind, *in.Enabled).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(409, "repository_limit", "每个项目最多 64 个远程仓库")
		}
		if err != nil {
			return nil, err
		}
	} else {
		if old.Active && (in.URL != old.URL || in.Kind != old.Kind) {
			return nil, api.Fail(409, "repository_active", "当前源码的地址和构建类型不可修改，请先切换源码")
		}
		_, err := tx.Exec(ctx, `UPDATE project_repository SET name=$2,url=$3,kind=$4,enabled=$5,version=version+1,
    refs=CASE WHEN url=$3 THEN refs ELSE '[]'::jsonb END,operation='',state='idle',error='' WHERE id=$1`, id, in.Name, in.URL, in.Kind, *in.Enabled)
		if err != nil {
			return nil, err
		}
	}
	return map[string]string{"id": strconv.FormatInt(id, 10)}, nil
}
