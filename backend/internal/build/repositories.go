package build

import (
	"context"
	"encoding/json"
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

func (v remoteRef) valid() bool {
	return gitCommit.MatchString(v.Commit) && len(v.Ref) <= 240 && !strings.ContainsAny(v.Ref, "\r\n\x00") &&
		(strings.HasPrefix(v.Ref, "refs/heads/") || strings.HasPrefix(v.Ref, "refs/tags/"))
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

// A quoted empty digest matches the absence of an explicit binding.
var bindingETag = regexp.MustCompile(`^"([a-f0-9]{64})?"$`)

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
		var pipeline int64
		if q.Has("pipeline_id") {
			var ok bool
			pipeline, ok = repositoryPipeline(q.Get("pipeline_id"))
			if len(q["pipeline_id"]) != 1 || !ok {
				return nil, api.Fail(400, "invalid_query", "请检查流水线标识")
			}
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared($1)", -project); err != nil {
			return nil, err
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
		if err != nil {
			return nil, err
		}
		binding, err := readRepositoryBinding(ctx, tx, project, pipeline)
		if err != nil {
			return nil, err
		}
		var sha string
		if binding != nil {
			sha = binding.SHA
		} else if pipeline == 0 {
			// An operator-supplied snapshot has no remote repository record.
			err = tx.QueryRow(ctx, `SELECT coalesce((SELECT archive_sha FROM local_source WHERE project_id=$1),'')`, project).Scan(&sha)
		}
		directory := map[string]any{"items": items, "binding": binding, "binding_sha": sha}
		if pipeline != 0 && binding == nil {
			var selection sourceSelection
			var pending bool
			var problem string
			err = tx.QueryRow(ctx, `SELECT n.source_request,coalesce(r.state='pending',false),coalesce(r.error,'')
                FROM named_pipeline n LEFT JOIN project_repository r ON r.project_id=n.project_id
                  AND r.id=(n.source_request->>'repository_id')::bigint AND r.requested_pipeline_id=n.id
                WHERE n.project_id=$1 AND n.id=$2 AND n.source_request IS NOT NULL AND NOT n.archived`,
				project, pipeline).Scan(&selection, &pending, &problem)
			if err == nil {
				directory["source_required"] = true
				directory["source_pending"] = pending
				aliases := make([]string, len(selection.Sources))
				for i, source := range selection.Sources {
					aliases[i] = source.Alias
				}
				directory["source_aliases"] = aliases
				if slices.Contains(g, "project.manage") {
					directory["source_request"] = selection
					directory["source_error"] = problem
				}
			} else if errors.Is(err, pgx.ErrNoRows) {
				err = nil
			}
		}
		return directory, err
	}
	if err := api.Require(r, tx, actor, "project.manage"); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -project); err != nil {
		return nil, err
	}
	data, err := changeRepository(r, tx, actor, project)
	return data, repositoryConflict(err)
}

func repositoryConflict(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return api.Fail(409, "repository_conflict", "仓库名称或地址重复，或项目正在同步")
	}
	return err
}

func changeRepository(r *http.Request, tx pgx.Tx, actor api.Actor, project int64) (any, error) {
	ctx := r.Context()
	if rid := r.PathValue("repository_id"); rid != "" && !validNumber(rid, 1) {
		return nil, api.Fail(404, "not_found", "仓库不存在")
	}
	id, _ := strconv.ParseInt(r.PathValue("repository_id"), 10, 64)
	var old repository
	conflict := repositoryChanged()
	if id != 0 {
		var err error
		old, err = lockRepository(ctx, tx, project, id)
		if err != nil {
			return nil, err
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
		var in repositoryAction
		if err := api.Decode(r, &in); err != nil {
			return nil, err
		}
		return queueRepository(r, tx, actor, project, old, in, strings.HasSuffix(r.Pattern, "/sync"))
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

type sourceRequest struct {
	Version int64              `json:"version,string"`
	Sources []repositorySource `json:"extra_sources"`
	remoteRef
}

type sourceSelection struct {
	RepositoryID int64 `json:"repository_id,string"`
	sourceRequest
}

type repositoryAction struct {
	Pipeline json.RawMessage `json:"pipeline_id"`
	sourceRequest
}

func repositoryChanged() error {
	return api.Fail(409, "repository_changed", "仓库正在同步或已变更，请刷新")
}

func lockRepository(ctx context.Context, tx pgx.Tx, project, id int64) (repository, error) {
	rows, err := tx.Query(ctx, repositoryFields+" AND r.id=$2 FOR UPDATE OF r", project, id)
	if err != nil {
		return repository{}, err
	}
	old, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[repository])
	if errors.Is(err, pgx.ErrNoRows) {
		return repository{}, api.Fail(404, "not_found", "仓库不存在")
	}
	if err != nil {
		return repository{}, err
	}
	pending, active, err := repositoryUsage(ctx, tx, project, id)
	if err != nil {
		return repository{}, err
	}
	old.Active = old.Active || active
	if old.State == "pending" || pending {
		return repository{}, repositoryChanged()
	}
	return old, nil
}

func queueInitialSource(r *http.Request, tx pgx.Tx, actor api.Actor, project int64, pid string, selection sourceSelection) error {
	old, err := lockRepository(r.Context(), tx, project, selection.RepositoryID)
	if err != nil {
		return err
	}
	rawID, _ := json.Marshal(pid)
	_, err = queueRepository(r, tx, actor, project, old, repositoryAction{rawID, selection.sourceRequest}, true)
	return repositoryConflict(err)
}

// Both creation and rebinding validate the same remote revisions, aliases,
// target template and queue state in the caller's project-locked transaction.
func queueRepository(r *http.Request, tx pgx.Tx, actor api.Actor, project int64, old repository, in repositoryAction, sync bool) (any, error) {
	ctx, id := r.Context(), old.ID
	if in.Version != old.Version || !old.Enabled {
		return nil, repositoryChanged()
	}
	op := "probe"
	var pipeline int64
	pins := []queuedSource{}
	var expected string
	if sync {
		op = "sync"
		if !slices.Contains(old.Refs, in.remoteRef) {
			return nil, api.Fail(409, "ref_changed", "请先测试连接并重新选择分支或标签")
		}
		if in.Pipeline != nil {
			var pid string
			if err := json.Unmarshal(in.Pipeline, &pid); err != nil {
				return nil, api.Fail(422, "invalid_input", "请检查流水线标识")
			}
			var ok bool
			pipeline, ok = repositoryPipeline(pid)
			if !ok {
				return nil, api.Fail(422, "invalid_input", "请检查流水线标识")
			}
		}
		target, err := syncTarget(ctx, tx, project, pipeline, old.Kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(409, "pipeline_unavailable", "流水线不可用或构建类型不匹配")
		}
		if err != nil {
			return nil, err
		}
		// The primary repository revision alone cannot protect against a
		// different repository replacing this target while the form is open.
		if tags := r.Header.Values("If-Match"); len(tags) > 0 {
			if len(tags) != 1 || !bindingETag.MatchString(tags[0]) {
				return nil, api.Fail(422, "invalid_input", "请提供带双引号的源码摘要")
			}
			if tags[0] != `"`+target.sha+`"` {
				return nil, api.Fail(409, "source_changed", "源码版本已变更，请刷新后重新选择")
			}
		}
		if target.hasExtras && in.Sources == nil {
			return nil, api.Fail(409, "extra_sources", "请明确选择附加仓库或提交空列表解除绑定")
		}
		pins, err = pinSources(ctx, tx, project, id, in.Sources)
		if err != nil {
			return nil, err
		}
		if !target.options.available(revisionsOf(pins)) {
			return nil, missingAlias()
		}
		busy, err := sourceBusy(ctx, tx, project, pipeline)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, api.Fail(409, "source_busy", "请等待使用此源码的构建完成")
		}
		expected = target.precondition(pipeline, pins)
		if pipeline != 0 && target.sha == "" {
			// A failed first checkout can be retried with a new selection.
			// Keep it even when the repository is subsequently probed again.
			if in.Sources == nil {
				in.Sources = []repositorySource{}
			}
			_, err = tx.Exec(ctx, `UPDATE named_pipeline SET source_request=$3
                    WHERE project_id=$1 AND id=$2 AND source_request IS NOT NULL`, project, pipeline, sourceSelection{id, in.sourceRequest})
			if err != nil {
				return nil, err
			}
		}
	} else if in.Ref != "" || in.Commit != "" || in.Pipeline != nil || in.Sources != nil {
		return nil, api.Fail(422, "invalid_input", "测试连接无需指定提交或流水线")
	}
	_, err := tx.Exec(ctx, `UPDATE project_repository SET operation=$2,state='pending',error='',requested_by=$3,requested_at=now(),
    requested_ref=$4,requested_commit=$5,expected_sha=$6,lease_until=NULL,version=version+1,
    requested_pipeline_id=NULLIF($7::bigint,0),requested_sources=$8 WHERE id=$1`, id, op, actor.ID, in.Ref, in.Commit, expected, pipeline, pins)
	return map[string]string{"id": strconv.FormatInt(id, 10)}, err
}
