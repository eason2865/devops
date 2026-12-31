package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/quality"
	"github.com/jackc/pgx/v5"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/variables", variables)
	api.Handle(m, "PATCH /api/projects/{id}/variables", variables)
	registerRepositories(m)
	api.Handle(m, "GET /api/projects/{id}/runs/{run_id}/images", listImages)
	api.Handle(m, "POST /api/projects/{id}/runs/{run_id}/images", registerImage)
	api.Handle(m, "GET /api/projects/{id}/git", gitSettings)
	api.Handle(m, "PATCH /api/projects/{id}/git", gitSettings)
	api.Handle(m, "GET /api/projects/{id}/pipelines", directory)
	api.Handle(m, "POST /api/projects/{id}/pipelines", saveNamed)
	api.Handle(m, "PATCH /api/projects/{id}/pipelines/{pipeline_id}", saveNamed)
	api.Handle(m, "DELETE /api/projects/{id}/pipelines/{pipeline_id}/source", inheritSource)
	api.Handle(m, "GET /api/projects/{id}/pipeline", configuration)
	api.Handle(m, "PATCH /api/projects/{id}/pipeline", configuration)
	api.Handle(m, "GET /api/projects/{id}/runs", list)
	api.Handle(m, "GET /api/projects/{id}/runs/{run_id}/logs", logs)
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
	VariablesVersion int64 `json:"variables_version,string"`
	input
	RuntimeSources      *runtimeSources   `json:"runtime_sources,omitempty"`
	Extras              []sourceRevision  `json:"extra_sources"`
	ID                  string            `json:"id"`
	Status              string            `json:"status"`
	SHA                 string            `json:"sha"`
	Digest              string            `json:"artifact_digest"`
	Bundle              string            `json:"bundle_status"`
	Check               string            `json:"check_status,omitempty"`
	Reason              string            `json:"reason"`
	Created             string            `json:"created_at"`
	RerunOf             string            `json:"rerun_of"`
	CanCancel           bool              `json:"can_cancel"`
	CanRerun            bool              `json:"can_rerun"`
	Stages              []string          `json:"stages"`
	PipelineVersion     int64             `json:"pipeline_version,string"`
	StageStatus         map[string]string `json:"stage_status"`
	PipelineID          string            `json:"pipeline_id"`
	PipelineName        string            `json:"pipeline_name"`
	Groups              [][]string        `json:"groups"`
	Branches            branchPlan        `json:"branches,omitempty"`
	GroupNames          []string          `json:"group_names"`
	TaskOptions         taskOptions       `json:"task_options"`
	SnapshotUnavailable bool              `json:"snapshot_unavailable,omitempty"`
	author              int64
}

const columns = "id::text, status, template_ref, source_ref, sha, extra_sources, artifact_digest, coalesce(nullif(reason,''),rerun_reason), created_at, coalesce(rerun_of::text,''), created_by, stages, pipeline_version, stage_status,bundle_status,coalesce(pipeline_id::text,'default'),pipeline_name,stage_groups,group_names,task_options,variables_version,stage_branches,runtime_sources"

// Decode after Scan so invalid nested JSON in one old run cannot abort
// a result set or keep the queue from advancing. Never infer missing links.
type storedSnapshot struct {
	extras, states, groups, branches, options json.RawMessage
}

func (s storedSnapshot) load(x *run) bool {
	if json.Unmarshal(s.extras, &x.Extras) != nil || !validRevisions(x.Extras) ||
		json.Unmarshal(s.states, &x.StageStatus) != nil ||
		json.Unmarshal(s.groups, &x.Groups) != nil ||
		json.Unmarshal(s.branches, &x.Branches) != nil ||
		json.Unmarshal(s.options, &x.TaskOptions) != nil || !x.TaskOptions.available(x.Extras) {
		return false
	}
	if len(x.Groups) == 0 {
		x.Groups = serial(x.Stages)
		x.GroupNames = make([]string, len(x.Groups))
	}
	return x.Branches.matches(x.Stages, x.Groups, x.TaskOptions)
}

func (b binding) readRun(row pgx.Row, user int64, access grants) (run, error) {
	var x run
	var at time.Time
	var raw storedSnapshot
	var runtime json.RawMessage
	err := row.Scan(&x.ID, &x.Status, &x.Template, &x.Source, &x.SHA, &raw.extras, &x.Digest, &x.Reason, &at, &x.RerunOf, &x.author, &x.Stages, &x.PipelineVersion, &raw.states, &x.Bundle, &x.PipelineID, &x.PipelineName, &raw.groups, &x.GroupNames, &raw.options, &x.VariablesVersion, &raw.branches, &runtime)
	if err != nil {
		return run{}, err
	}
	if !raw.load(&x) || runtime != nil && (json.Unmarshal(runtime, &x.RuntimeSources) != nil || x.RuntimeSources == nil || !x.RuntimeSources.matches(x.Source, x.Extras)) {
		x.RuntimeSources = nil
		x.SnapshotUnavailable = true
		x.Extras = []sourceRevision{}
		x.StageStatus = map[string]string{}
		x.Groups, x.GroupNames, x.Branches = [][]string{}, []string{}, nil
		x.TaskOptions = taskOptions{}
	}
	b = b.forPipeline(x.PipelineID, x.Template)
	x.CanCancel = access.canCancel() && user == x.author && (x.Status == "pending" || x.Status == "running")
	x.CanRerun = runtime == nil && access.canDispatch(true) && (x.Status == "succeeded" || x.Status == "failed" || x.Status == "canceled") &&
		b.bound() && x.input == b.input && x.SHA == b.sha && slices.Equal(x.Extras, b.extras) &&
		!x.SnapshotUnavailable && defaultPipeline(b.Template).accepts(x.Stages)
	x.Created = at.UTC().Format(time.RFC3339Nano)
	return x, nil
}

func authorize(r *http.Request, tx pgx.Tx, a api.Actor) (int64, grants, binding, error) {
	id, access, err := projectAccess(r, tx, a)
	if err != nil {
		return 0, nil, binding{}, err
	}
	source, err := current(r.Context(), tx, id)
	return id, access, source, err
}

func projectAccess(r *http.Request, tx pgx.Tx, a api.Actor) (int64, grants, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return 0, nil, api.Fail(400, "invalid_project", "项目编号无效")
	}
	access, err := membership(r.Context(), tx, id, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return 0, nil, err
	}
	if !access.canView() {
		return 0, nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	return id, access, nil
}

func options(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, access, src, err := authorize(r, tx, a)
	if err != nil {
		return nil, err
	}
	independent := false
	pid := "default"
	needsSource := false
	if q := r.URL.Query(); q.Has("pipeline_id") {
		pid = q.Get("pipeline_id")
		if len(q["pipeline_id"]) != 1 || pid == "" {
			return nil, invalidPipeline()
		}
		if pid != "default" {
			p, err := selectPipeline(r, tx, id, src.Template, pid)
			if err != nil {
				return nil, err
			}
			needsSource = p.SourceRequired
			if !needsSource {
				src, err = src.withSources(r.Context(), tx, id, pid)
				if err != nil {
					return nil, err
				}
				_, independent = src.overrides[pid]
				src = src.forPipeline(pid, "local-"+p.Kind+"@1")
			}
		}
	}
	rights, err := runPermissions(r, tx, a, access, []string{pid})
	if err != nil {
		return nil, err
	}
	result := map[string]any{"can_run": rights[pid].CanRun, "run_restricted": rights[pid].Restricted}
	if needsSource || !src.bound() {
		result["templates"] = []map[string]string{}
		result["sources"] = []map[string]string{}
		return result, nil
	}
	templateName, sourceName := src.names()
	result["templates"] = []map[string]string{{"ref": src.Template, "name": templateName}}
	result["sources"] = []map[string]any{{"ref": src.Source, "name": sourceName, "sha": src.sha, "extra_sources": src.extras}}
	if independent {
		result["independent"] = true
	}
	return result, nil
}

// Lock the project before membership, in the same order as settings edits.
// Existing runs deliberately continue. Only admission of a new run is paused.
func checkAdmission(r *http.Request, tx pgx.Tx, a api.Actor, rerun bool) error {
	var paused bool
	err := tx.QueryRow(r.Context(), `SELECT builds_paused FROM project WHERE id=$1 AND ($3 OR EXISTS
        (SELECT 1 FROM member WHERE project_id=$1 AND principal_id=$2)) FOR SHARE`, r.PathValue("id"), a.ID, a.Admin).Scan(&paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return err
	}
	if !paused {
		return api.LockCIRun(r, tx)
	}
	permission := "pipeline.run"
	if rerun {
		permission = "pipeline.rerun"
	}
	if err := api.Require(r, tx, a, permission); err != nil {
		return err
	}
	return api.Fail(409, "builds_paused", "项目已暂停新构建")
}

func create(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := checkAdmission(r, tx, a, false); err != nil {
		return nil, err
	}
	id, access, src, err := authorize(r, tx, a)
	if err != nil {
		return nil, err
	}
	if !access.canDispatch(false) {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	var in struct {
		input
		Runtime         json.RawMessage `json:"runtime_sources"`
		ArchiveSHA      string          `json:"archive_sha"`
		GitHub          *gitPush        `json:"github,omitempty"`
		Pipeline        string          `json:"pipeline_id"`
		PipelineVersion json.RawMessage `json:"pipeline_version"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	var selection *runtimeSources
	if in.Runtime != nil {
		if api.IsExternal(r) || !access.canExecute(false, true) {
			return nil, api.Fail(403, "forbidden", "仅有项目管理和构建权限的控制台用户可临时选择源码")
		}
		if in.GitHub != nil || in.PipelineVersion == nil || in.ArchiveSHA == "" || readCommand(bytes.NewReader(in.Runtime), &selection) != nil || selection == nil {
			return nil, api.Fail(422, "invalid_input", "临时构建需指定完整的仓库引用、流水线版本及当前源码摘要，不接受推送事件")
		}
	}
	p, err := selectPipeline(r, tx, id, src.Template, in.Pipeline)
	if err != nil {
		return nil, err
	}
	if err = api.RequireCIRun(r, tx, a, p.ID); err != nil {
		return nil, err
	}
	if p.SourceRequired {
		return nil, sourceRequired()
	}
	src, err = src.withSources(r.Context(), tx, id, p.ID)
	if err != nil {
		return nil, err
	}
	if _, independent := src.overrides[p.ID]; independent && in.GitHub != nil {
		return nil, api.Fail(409, "git_changed", "独立绑定的流水线不接受项目推送")
	}
	src = src.forPipeline(p.ID, "local-"+p.Kind+"@1")
	if !p.TaskOptions.available(src.extras) {
		return nil, missingAlias()
	}
	if !src.bound() || in.input != src.input {
		return nil, api.Fail(400, "unsupported_build", "构建模板或来源与项目绑定不一致")
	}
	// The primary ref alone cannot distinguish two sets of auxiliary commits.
	if (in.ArchiveSHA != "" || len(src.extras) > 0 && in.GitHub == nil) && in.ArchiveSHA != src.sha {
		return nil, api.Fail(409, "source_changed", "源码版本已变更，请刷新后重新选择")
	}
	// Compare the exact snapshot we are about to persist. Omission selects
	// the current revision, while "0" pins the initial default pipeline.
	if in.PipelineVersion != nil {
		var version string
		if json.Unmarshal(in.PipelineVersion, &version) != nil || !validNumber(version, 0) {
			return nil, api.Fail(422, "invalid_input", "流水线版本必须是非负整数字符串")
		}
		if version != strconv.FormatInt(p.Version, 10) {
			return nil, pipelineChanged()
		}
	}
	if !p.validPlan(p.Stages, p.Groups, p.Branches, p.TaskOptions) {
		return nil, invalidPipeline()
	}
	var baseSHA string
	if selection != nil {
		work, err := resolveRuntimeSources(r.Context(), tx, id, p.ID, src.sha, *selection)
		if err != nil {
			return nil, err
		}
		baseSHA, src.sha = src.sha, ""
		src.Source = "git@" + work.Commit
		src.extras = revisionsOf(work.Sources)
	}
	vars, err := readVariables(r.Context(), tx, id)
	if err != nil {
		return nil, err
	}
	effective, err := vars.freeze(p.Stages, p.TaskOptions)
	if err != nil {
		return nil, err
	}
	item, err := src.readRun(tx.QueryRow(r.Context(), `INSERT INTO build_run(project_id,created_by,template_ref,source_ref,sha,stages,pipeline_version,pipeline_id,pipeline_name,stage_groups,group_names,task_options,extra_sources,variables_version,stage_branches,runtime_sources,source_base_sha)
        VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'default')::bigint,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING `+columns, id, a.ID, src.Template, src.Source, src.sha, p.Stages, p.Version, p.ID, p.Name, p.Groups, p.GroupNames, effective, src.extras, vars.Version, p.Branches, selection, baseSHA), a.ID, access)
	if err == nil && in.GitHub != nil {
		err = in.GitHub.record(r, tx, id, item)
	}
	return item, err
}

func list(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id, access, src, err := authorize(r, tx, a)
	if err != nil {
		return nil, err
	}
	var paused bool
	if access.canDispatch(true) {
		src, err = src.withSources(r.Context(), tx, id, "")
		if err != nil {
			return nil, err
		}
		if err := tx.QueryRow(r.Context(), "SELECT builds_paused FROM project WHERE id=$1", id).Scan(&paused); err != nil {
			return nil, err
		}
	}
	limit := 20
	if s := r.URL.Query().Get("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 1 || limit > 100 {
			return nil, api.Fail(400, "invalid_limit", "每页数量须为 1 到 100")
		}
	}
	query := "SELECT " + columns + " FROM build_run WHERE project_id=$1"
	values := r.URL.Query()
	view := values.Get("view")
	if len(values["view"]) > 1 || view != "" && view != "artifacts" && view != "release" {
		return nil, api.Fail(400, "invalid_view", "构建视图无效")
	}
	// Apply view filters before the cursor and limit so an entire page of
	// pending or unchecked builds cannot hide eligible older artifacts.
	if view == "release" || view == "artifacts" {
		query += " AND status='succeeded'"
	}
	if view == "release" {
		if !slices.Contains(access, "release.create") {
			return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
		}
		query += " AND " + quality.ReleasableSQL + " AND bundle_status='retained' AND " + quality.BuildStatusSQL + "='passed'"
	}
	args := []any{id, limit + 1}
	if s := r.URL.Query().Get("cursor"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		query += " AND (created_at,id)<(SELECT created_at,id FROM build_run WHERE project_id=$1 AND id=$3)"
		args = append(args, n)
	}
	if values.Has("pipeline_id") {
		pid := values.Get("pipeline_id")
		if len(values["pipeline_id"]) != 1 || (pid != "default" && !validNumber(pid, 1)) {
			return nil, api.Fail(400, "invalid_id", "资源编号格式无效")
		}
		if pid == "default" {
			query += " AND pipeline_id IS NULL"
		} else {
			args = append(args, pid)
			query += " AND pipeline_id=$" + strconv.Itoa(len(args))
		}
	}
	if modes, ok := values["delivery_mode"]; ok {
		if view != "release" || len(modes) != 1 || modes[0] != "site" && modes[0] != "stack" {
			return nil, api.Fail(400, "invalid_query", "请检查发布制品类型")
		}
		args = append(args, "local-"+modes[0]+"@1")
		query += " AND template_ref=$" + strconv.Itoa(len(args))
	}
	search, err := api.RecordFilter(r, "build_run.id", "CASE WHEN pipeline_id IS NULL THEN 'Default pipeline 默认流水线' ELSE pipeline_name END, source_ref, template_ref, sha, artifact_digest, status, runtime_sources->>'ref', jsonb_path_query_array(runtime_sources,'$.extra_sources[*].ref')::text", &args)
	if err != nil {
		return nil, err
	}
	query += search
	rows, err := tx.Query(r.Context(), query+" ORDER BY build_run.created_at DESC,build_run.id DESC LIMIT $2", args...)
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
		item, err := src.readRun(rows, a.ID, access)
		if err != nil {
			return nil, err
		}
		item.CanRerun = item.CanRerun && !paused
		if view == "release" {
			item.Check = "passed"
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if err = filterReruns(r, tx, a, access, items); err != nil {
		return nil, err
	}
	return api.Page(items, next), nil
}

// Lock the original row so a concurrent completion and cancellation cannot
// both succeed. Only local, side-effect-free jobs may be canceled this way.
func action(rerun bool) api.Handler {
	return func(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
		if rerun {
			if err := checkAdmission(r, tx, a, true); err != nil {
				return nil, err
			}
		}
		id, access, src, err := authorize(r, tx, a)
		if err != nil {
			return nil, err
		}
		if (rerun && !access.canDispatch(true)) || (!rerun && !access.canCancel()) {
			return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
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
		if rerun {
			src, err = src.withSources(ctx, tx, id, "")
			if err != nil {
				return nil, err
			}
		}
		old, err := src.readRun(tx.QueryRow(ctx, "SELECT "+columns+" FROM build_run WHERE project_id=$1 AND id=$2 FOR UPDATE", id, rid), a.ID, access)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, missing
		}
		if err != nil {
			return nil, err
		}
		if rerun {
			if err = api.RequireCIRun(r, tx, a, old.PipelineID); err != nil {
				return nil, err
			}
			if !old.CanRerun {
				return nil, api.Fail(409, "cannot_rerun", "运行尚未结束或原始构建输入已不可用")
			}
			return src.readRun(tx.QueryRow(ctx, `INSERT INTO build_run(project_id,created_by,template_ref,source_ref,sha,rerun_of,rerun_reason,stages,pipeline_version,pipeline_id,pipeline_name,stage_groups,group_names,task_options,extra_sources,variables_version,stage_branches)
                VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,'default')::bigint,$11,$12,$13,$14,$15,$16,$17) RETURNING `+columns, id, a.ID, old.Template, old.Source, old.SHA, rid, reason, old.Stages, old.PipelineVersion, old.PipelineID, old.PipelineName, old.Groups, old.GroupNames, old.TaskOptions, old.Extras, old.VariablesVersion, old.Branches), a.ID, access)
		}
		if old.author != a.ID {
			return nil, api.Fail(403, "forbidden", "只能取消自己发起的运行")
		}
		if !old.CanCancel {
			return nil, api.Fail(409, "cannot_cancel", "运行已结束，无法取消")
		}
		canceled, err := src.readRun(tx.QueryRow(ctx, `UPDATE build_run SET status='canceled',reason=$3,lease_until=NULL,source_lease_until=NULL,
            stage_status=coalesce((SELECT jsonb_object_agg(key,CASE WHEN value='running' THEN 'canceled' ELSE value END)
                FROM jsonb_each_text(stage_status)),'{}'::jsonb)
             WHERE project_id=$1 AND id=$2 RETURNING `+columns, id, rid, reason), a.ID, access)
		if err != nil {
			return nil, err
		}
		items := []run{canceled}
		if err = filterReruns(r, tx, a, access, items); err != nil {
			return nil, err
		}
		return items[0], nil
	}
}
