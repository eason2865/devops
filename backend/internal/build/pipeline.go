package build

import (
	"bytes"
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

type pipeline struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Kind           string      `json:"kind"`
	Version        int64       `json:"version,string"`
	Stages         []string    `json:"stages"`
	Groups         [][]string  `json:"groups"`
	Branches       branchPlan  `json:"branches,omitempty"`
	GroupNames     []string    `json:"group_names"`
	TaskOptions    taskOptions `json:"task_options"`
	Archived       bool        `json:"archived"`
	SourceRequired bool        `json:"source_required"`
}

func serial(stages []string) [][]string {
	out := make([][]string, len(stages))
	for i, s := range stages {
		out[i] = []string{s}
	}
	return out
}

const supportedTemplatesSQL = "('local-stack@1','local-site@1','local-archive@1')"

func validSourceKind(kind string) bool {
	return defaultPipeline("local-"+kind+"@1").Kind != "unbound"
}

func defaultPipeline(template string) pipeline {
	p := pipeline{ID: "default", Name: "Default", Kind: "unbound", TaskOptions: taskOptions{}, Stages: []string{}}
	switch template {
	case "local-archive@1":
		p.Kind, p.Stages = "archive", []string{"build"}
	case "local-stack@1":
		p.Kind, p.Stages = "stack", []string{"verify", "contract", "guards", "backend", "frontend"}
	case "local-site@1":
		p.Kind, p.Stages = "site", []string{"unit", "bundle", "browser"}
	}
	p.Groups = serial(p.Stages)
	p.Branches = branchPlan{}
	p.GroupNames = make([]string, len(p.Groups))
	return p
}

type taskOption struct {
	Name        string            `json:"name"`
	Timeout     int               `json:"timeout_seconds"`
	Parameters  map[string]string `json:"parameters"`
	SourceAlias string            `json:"source_alias,omitempty"`
	Path        string            `json:"path,omitempty"`
	Inputs      taskInputs        `json:"inputs,omitempty"`
	MinCoverage coverageThreshold `json:"min_coverage,omitzero"`
}
type taskOptions map[string]taskOption
type taskInputs []string

func (inputs *taskInputs) UnmarshalJSON(raw []byte) error {
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil || ids == nil {
		return errors.New("inputs must be an array of task IDs")
	}
	*inputs = ids
	return nil
}

func artifactProducer(id string) bool {
	base, _, _ := strings.Cut(id, ".")
	switch base {
	case "shell", "python", "node", "build", "test":
		return true
	}
	return false
}

// Only preceding stages and earlier tasks on this branch have completed.
// The flattened task order also contains peers that may still be running.
func (inputs taskInputs) valid(consumer string, preceding, upstream []string) bool {
	if len(inputs) == 0 {
		return true
	}
	base, _, _ := strings.Cut(consumer, ".")
	if len(inputs) > 8 || !artifactProducer(consumer) && base != "gotest" && base != "nodetest" {
		return false
	}
	for i, producer := range inputs {
		if !artifactProducer(producer) || slices.Contains(inputs[:i], producer) ||
			!slices.Contains(preceding, producer) && !slices.Contains(upstream, producer) {
			return false
		}
	}
	return true
}

var parameterName = regexp.MustCompile(`^CI_[A-Z][A-Z0-9_]{0,31}$`)
var sensitiveName = regexp.MustCompile(`PASSWORD|PASSWD|SECRET|TOKEN|CREDENTIAL|PRIVATE_KEY|API_KEY`)

func validParameter(key, value string) bool {
	return parameterName.MatchString(key) && !sensitiveName.MatchString(key) && utf8.RuneCountInString(value) <= 256 && strings.IndexFunc(value, unicode.IsControl) < 0 && !strings.ContainsAny(value, "\u2028\u2029")
}

// Portable tasks resolve paths inside a pinned Git checkout. The API accepts
// a file or directory, never a shell command or an operator path.
var taskPath = regexp.MustCompile(`^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)*$`)
var atoms = map[string]string{
	"shell": ".sh", "python": ".py", "node": ".mjs", "files": "", "gotest": "", "nodetest": "",
}

func (opt taskOption) validTarget(id string) bool {
	kind, _, _ := strings.Cut(id, ".")
	if opt.MinCoverage.enabled && !canReportTests(kind) {
		return false
	}
	ext, portable := atoms[kind]
	if !portable {
		return opt.SourceAlias == "" && opt.Path == ""
	}
	if opt.SourceAlias != "" && !sourceAlias.MatchString(opt.SourceAlias) {
		return false
	}
	if opt.Path == "" {
		return kind == "gotest" || kind == "nodetest"
	}
	if len(opt.Path) > 200 || !taskPath.MatchString(opt.Path) || !strings.HasSuffix(opt.Path, ext) {
		return false
	}
	for _, part := range strings.Split(opt.Path, "/") {
		if part == "." || part == ".." || part == ".sources" {
			return false
		}
	}
	return true
}

func (opts taskOptions) valid(stages []string) bool {
	for _, id := range stages {
		if !opts[id].validTarget(id) {
			return false
		}
	}
	for id, opt := range opts {
		if !slices.Contains(stages, id) || strings.TrimSpace(opt.Name) == "" || utf8.RuneCountInString(opt.Name) > 64 || strings.IndexFunc(opt.Name, unicode.IsControl) >= 0 || strings.ContainsAny(opt.Name, "\u2028\u2029") || opt.Timeout < 1 || opt.Timeout > 900 || opt.Parameters == nil || len(opt.Parameters) > 16 {
			return false
		}
		for key, value := range opt.Parameters {
			if !validParameter(key, value) {
				return false
			}
		}
	}
	// The complete assignment must fit in one Kubernetes environment variable.
	data, err := json.Marshal(opts)
	return err == nil && len(data) <= 64<<10
}

func (p pipeline) accepts(stages []string) bool {
	required := defaultPipeline("local-" + p.Kind + "@1").Stages
	if len(required) == 0 || len(stages) == 0 || len(stages) > 24 {
		return false
	}
	allowed := required
	if p.Kind == "archive" {
		// Either primary can run alone. A copy always needs its own primary.
		allowed, required = []string{"build", "test"}, nil
	}
	seen := map[string]bool{}
	browser := false
	for _, id := range stages {
		base, n, copy := strings.Cut(id, ".")
		_, portable := atoms[base]
		if seen[id] || (!portable && !slices.Contains(allowed, base)) || copy && (len(n) > 2 || !validNumber(n, 2)) || browser && base == "bundle" {
			return false
		}
		if copy {
			required = append(required, base)
		}
		seen[id] = true
		browser = browser || base == "browser"
	}
	for _, id := range required {
		if !seen[id] {
			return false
		}
	}
	return true
}

// A plan is ordered by stage, parallel branch, then serial task. Older plans
// only have groups. Each task in such a group is an independent branch.
type branchPlan [][][]string

func (b branchPlan) group(index int, tasks []string) [][]string {
	if len(b) == 0 {
		return serial(tasks)
	}
	return b[index]
}

func (b branchPlan) hasChain() bool {
	for _, branches := range b {
		for _, chain := range branches {
			if len(chain) > 1 {
				return true
			}
		}
	}
	return false
}

func (p pipeline) validPlan(stages []string, groups [][]string, plan branchPlan, opts taskOptions) bool {
	return p.accepts(stages) && plan.matches(stages, groups, opts)
}

// History can contain tasks such as api and worker from earlier toolchains.
// Display valid graphs even when the current template cannot run them.
func (plan branchPlan) matches(stages []string, groups [][]string, opts taskOptions) bool {
	if !opts.valid(stages) || len(plan) != 0 && len(plan) != len(groups) {
		return false
	}
	i := 0
	for g, group := range groups {
		if len(group) == 0 || i+len(group) > len(stages) || !slices.Equal(group, stages[i:i+len(group)]) {
			return false
		}
		branches := plan.group(g, group)
		if len(branches) == 0 || len(branches) > 3 || !slices.Equal(slices.Concat(branches...), group) {
			return false
		}
		// accepts already checks bundle-before-browser in the flat order.
		// Within a stage that order only holds along a single branch.
		usesBundle, checksPage, relevant := false, false, 0
		for _, chain := range branches {
			if len(chain) == 0 {
				return false
			}
			related := false
			for j, id := range chain {
				if !opts[id].Inputs.valid(id, stages[:i], chain[:j]) {
					return false
				}
				base, _, _ := strings.Cut(id, ".")
				usesBundle = usesBundle || base == "bundle"
				checksPage = checksPage || base == "browser"
				related = related || base == "bundle" || base == "browser"
			}
			if related {
				relevant++
			}
		}
		if usesBundle && checksPage && relevant > 1 {
			return false
		}
		i += len(group)
	}
	return i == len(stages)
}

func validNumber(s string, min int64) bool {
	n, e := strconv.ParseInt(s, 10, 64)
	return e == nil && n >= min && strconv.FormatInt(n, 10) == s
}

func loadPipeline(r *http.Request, tx pgx.Tx, id int64, template string) (pipeline, error) {
	p := defaultPipeline(template)
	if p.Kind == "unbound" {
		return p, nil
	}
	err := tx.QueryRow(r.Context(), `SELECT version,stages,stage_groups,stage_branches,group_names,task_options FROM project_pipeline
        WHERE project_id=$1 AND kind=$2`, id, p.Kind).Scan(&p.Version, &p.Stages, &p.Groups, &p.Branches, &p.GroupNames, &p.TaskOptions)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, nil
	}
	if len(p.Groups) == 0 {
		p.Groups = serial(p.Stages)
		p.GroupNames = make([]string, len(p.Groups))
	}
	return p, err
}

func selectPipeline(r *http.Request, tx pgx.Tx, id int64, template, selected string) (pipeline, error) {
	if selected == "" || selected == "default" {
		return loadPipeline(r, tx, id, template)
	}
	if !validNumber(selected, 1) {
		return pipeline{}, invalidPipeline()
	}
	p := defaultPipeline(template)
	p.ID = selected
	err := tx.QueryRow(r.Context(), `SELECT name,kind,version,stages,stage_groups,stage_branches,group_names,task_options,source_request IS NOT NULL FROM named_pipeline
        WHERE project_id=$1 AND (kind IN ($2,'archive') OR source_request IS NOT NULL OR EXISTS (SELECT FROM pipeline_source s WHERE s.project_id=$1 AND s.pipeline_id=$3)) AND id=$3 AND NOT archived FOR SHARE`, id, p.Kind, selected).
		Scan(&p.Name, &p.Kind, &p.Version, &p.Stages, &p.Groups, &p.Branches, &p.GroupNames, &p.TaskOptions, &p.SourceRequired)
	if errors.Is(err, pgx.ErrNoRows) {
		return pipeline{}, api.Fail(404, "pipeline_unavailable", "流水线不存在或已归档")
	}
	return p, err
}

func sourceRequired() error {
	return api.Fail(409, "source_required", "请先在流水线中完成独立源码绑定")
}

func invalidPipeline() error {
	return api.Fail(422, "invalid_pipeline", "请检查请求字段与格式")
}

func pipelineChanged() error {
	return api.Fail(409, "pipeline_changed", "数据已变化，请刷新后重新确认。")
}

func pipelineConflict(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "pipeline_active_name" {
		return api.Fail(409, "pipeline_name_taken", "流水线名称已存在")
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return pipelineChanged()
	}
	return err
}

type order struct {
	Stages      []string    `json:"stages"`
	Groups      [][]string  `json:"groups"`
	Branches    branchPlan  `json:"branches"`
	GroupNames  []string    `json:"group_names"`
	TaskOptions taskOptions `json:"task_options"`
}

func (o *order) valid(p pipeline) bool {
	if o.TaskOptions == nil {
		o.TaskOptions = taskOptions{}
	}
	if o.Branches != nil && len(o.Branches) == 0 {
		return false
	}
	if o.Groups == nil {
		if o.Branches == nil {
			o.Groups = serial(o.Stages)
		} else {
			o.Groups = make([][]string, len(o.Branches))
			for i, branches := range o.Branches {
				o.Groups[i] = slices.Concat(branches...)
			}
		}
	}
	if o.GroupNames == nil {
		o.GroupNames = make([]string, len(o.Groups))
	}
	if len(o.GroupNames) != len(o.Groups) {
		return false
	}
	for i, name := range o.GroupNames {
		if utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return false
		}
		o.GroupNames[i] = strings.TrimSpace(name)
	}
	if !p.validPlan(o.Stages, o.Groups, o.Branches, o.TaskOptions) {
		return false
	}
	if !o.Branches.hasChain() {
		o.Branches = branchPlan{}
	}
	return true
}

func configuration(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	id, access, source, err := authorize(r, tx, actor)
	if err != nil {
		return nil, err
	}
	if r.Method != http.MethodPatch {
		return loadPipeline(r, tx, id, source.Template)
	}
	if !slices.Contains(access, "pipeline.edit") {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	var in struct {
		Version string `json:"version"`
		order
	}
	if err = api.Decode(r, &in); err != nil {
		return nil, err
	}
	p := defaultPipeline(source.Template)
	if !validNumber(in.Version, 0) || !in.valid(p) {
		return nil, invalidPipeline()
	}
	if !in.TaskOptions.available(source.extras) {
		return nil, missingAlias()
	}
	if err = in.checkVariables(r.Context(), tx, id); err != nil {
		return nil, err
	}
	var row pgx.Row
	if in.Version == "0" {
		row = tx.QueryRow(r.Context(), `INSERT INTO project_pipeline(project_id,kind,stages,version,stage_groups,group_names,task_options,stage_branches)
            VALUES($1,$2,$3,1,$4,$5,$6,$7) ON CONFLICT DO NOTHING RETURNING version`, id, p.Kind, in.Stages, in.Groups, in.GroupNames, in.TaskOptions, in.Branches)
	} else {
		row = tx.QueryRow(r.Context(), `UPDATE project_pipeline SET stages=$3,version=version+1,stage_groups=$5,group_names=$6,task_options=$7,stage_branches=$8
            WHERE project_id=$1 AND kind=$2 AND version=$4 RETURNING version`, id, p.Kind, in.Stages, in.Version, in.Groups, in.GroupNames, in.TaskOptions, in.Branches)
	}
	if err = row.Scan(&p.Version); err != nil {
		return nil, pipelineConflict(err)
	}
	p.Stages, p.Groups, p.Branches, p.GroupNames, p.TaskOptions = in.Stages, in.Groups, in.Branches, in.GroupNames, in.TaskOptions
	return p, nil
}

const directoryColumns = "id::text,name,kind,version,stages,stage_groups,stage_branches,group_names,task_options,archived,source_request IS NOT NULL"

func directory(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	id, access, source, err := authorize(r, tx, actor)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	archived := q.Get("archived") == "true"
	cursor := q.Get("cursor")
	if len(q["archived"]) > 1 || len(q["cursor"]) > 1 || q.Has("archived") && !archived && q.Get("archived") != "false" ||
		q.Has("cursor") && (!archived || !validNumber(cursor, 1)) {
		return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
	}
	if cursor == "" {
		cursor = "0"
	}
	p, err := loadPipeline(r, tx, id, source.Template)
	if err != nil {
		return nil, err
	}
	items := []pipeline{}
	if !archived {
		items = append(items, p)
	}
	rows, err := tx.Query(r.Context(), "SELECT "+directoryColumns+` FROM named_pipeline n WHERE project_id=$1
        AND (kind IN ($2,'archive') OR $3 OR source_request IS NOT NULL OR EXISTS (SELECT FROM pipeline_source s WHERE s.project_id=$1 AND s.pipeline_id=n.id))
        AND archived=$3 AND id>$4 ORDER BY id LIMIT CASE WHEN $3 THEN 33 ELSE 96 END`, id, p.Kind, archived, cursor)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pipeline])
	if err != nil {
		return nil, err
	}
	next := ""
	if archived && len(names) > 32 {
		next = names[31].ID
		names = names[:32]
	}
	items = append(items, names...)
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	rights, err := runPermissions(r, tx, actor, access, ids)
	if err != nil {
		return nil, err
	}
	page := make([]pipelineEntry, len(items))
	for i, item := range items {
		page[i] = pipelineEntry{item, rights[item.ID]}
	}
	return api.Page(page, next), nil
}

func saveNamed(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	id, access, err := projectAccess(r, tx, actor)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(access, "pipeline.edit") {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	var in struct {
		Kind     string          `json:"kind"`
		Version  string          `json:"version"`
		Name     string          `json:"name"`
		Archived bool            `json:"archived"`
		Source   json.RawMessage `json:"source"`
		order
	}
	if err = api.Decode(r, &in); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var selection *sourceSelection
	if in.Source != nil {
		if r.Method != http.MethodPost {
			return nil, invalidPipeline()
		}
		if api.IsExternal(r) || !slices.Contains(access, "project.manage") {
			return nil, api.Fail(403, "forbidden", "当前账号没有仓库管理权限。")
		}
		decoder := json.NewDecoder(bytes.NewReader(in.Source))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&selection) != nil || selection == nil || selection.RepositoryID <= 0 || selection.Version <= 0 || !selection.remoteRef.valid() {
			return nil, api.Fail(422, "invalid_input", "请检查仓库、版本和提交")
		}
	}
	// Serialize binding changes with admission and reruns without upgrading
	// a shared advisory lock.
	if in.Archived || selection != nil {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -id); err != nil {
			return nil, err
		}
	}
	source, err := current(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	p := defaultPipeline(source.Template)
	pid := r.PathValue("pipeline_id")
	create := r.Method == http.MethodPost
	if create && (in.Version != "" || in.Archived || p.Kind == "unbound" && selection == nil) ||
		!create && (!validNumber(pid, 1) || !validNumber(in.Version, 1)) {
		return nil, invalidPipeline()
	}
	if create {
		if selection != nil && validSourceKind(in.Kind) {
			p = defaultPipeline("local-" + in.Kind + "@1")
		} else if in.Kind == "archive" || p.Kind == "unbound" {
			p = defaultPipeline("local-archive@1")
		}
	} else {
		if err = lockConfiguration(ctx, tx, id); err != nil {
			return nil, err
		}
		p, err = selectPipeline(r, tx, id, source.Template, pid)
		if err != nil {
			return nil, err
		}
		source, err = source.withSources(ctx, tx, id, pid)
		if err != nil {
			return nil, err
		}
	}
	if in.Kind != "" && in.Kind != p.Kind {
		return nil, invalidPipeline()
	}
	var row pgx.Row
	if in.Archived {
		if in.Name != "" || in.Stages != nil || in.Groups != nil || in.Branches != nil || in.GroupNames != nil || in.TaskOptions != nil {
			return nil, invalidPipeline()
		}
		if _, bound := source.overrides[pid]; bound || p.SourceRequired {
			if err = checkSourceIdle(ctx, tx, id, pid); err != nil {
				return nil, err
			}
		}
		row = tx.QueryRow(ctx, `UPDATE named_pipeline SET archived=true,source_request=NULL,version=version+1
            WHERE project_id=$1 AND kind=$2 AND id=$3 AND version=$4 AND NOT archived
            RETURNING `+directoryColumns, id, p.Kind, pid, in.Version)
	} else {
		source = source.forPipeline(pid, "local-"+p.Kind+"@1")
		name := strings.TrimSpace(in.Name)
		if name == "" || strings.EqualFold(name, "Default") || name == "默认流水线" || utf8.RuneCountInString(name) > 64 ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || !in.valid(p) {
			return nil, invalidPipeline()
		}
		// A failed first checkout has no published snapshot. Allow edits to
		// remove obsolete task references without inheriting project aliases.
		// current() holds the shared binding lock against retry and publication.
		extras := source.extras
		if p.SourceRequired {
			if err = checkSourceIdle(ctx, tx, id, pid); err != nil {
				return nil, err
			}
			var requested []sourceRevision
			err = tx.QueryRow(ctx, `SELECT source_request->'extra_sources' FROM named_pipeline
                WHERE project_id=$1 AND id=$2 AND NOT archived AND source_request IS NOT NULL`, id, pid).Scan(&requested)
			if err != nil {
				return nil, err
			}
			extras = requested
		}
		// New independent sources are checked against resolved pins by queueRepository.
		if selection == nil && !in.TaskOptions.available(extras) {
			return nil, missingAlias()
		}
		if err = in.checkVariables(ctx, tx, id); err != nil {
			return nil, err
		}
		if create {
			// The configuration lock also protects the per-project count.
			var count int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM named_pipeline WHERE project_id=$1 AND kind=$2 AND NOT archived`, id, p.Kind).Scan(&count); err != nil {
				return nil, err
			}
			if count >= 32 {
				return nil, api.Fail(409, "pipeline_limit", "每种模板最多 32 条命名流水线")
			}
			// Reserve the independent binding here. queueInitialSource writes
			// only the validated selection before this transaction commits.
			row = tx.QueryRow(ctx, `INSERT INTO named_pipeline(project_id,kind,name,stages,stage_groups,group_names,task_options,stage_branches,source_request)
                VALUES($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $9 THEN '{}'::jsonb END) RETURNING `+directoryColumns, id, p.Kind, name, in.Stages, in.Groups, in.GroupNames, in.TaskOptions, in.Branches, selection != nil)
		} else {
			row = tx.QueryRow(ctx, `UPDATE named_pipeline SET name=$5,stages=$6,stage_groups=$7,group_names=$8,task_options=$9,stage_branches=$10,version=version+1
                WHERE project_id=$1 AND kind=$2 AND id=$3 AND version=$4 AND NOT archived
                RETURNING `+directoryColumns, id, p.Kind, pid, in.Version, name, in.Stages, in.Groups, in.GroupNames, in.TaskOptions, in.Branches)
		}
	}
	err = row.Scan(&p.ID, &p.Name, &p.Kind, &p.Version, &p.Stages, &p.Groups, &p.Branches, &p.GroupNames, &p.TaskOptions, &p.Archived, &p.SourceRequired)
	if err == nil && selection != nil {
		if err = queueInitialSource(r, tx, actor, id, p.ID, *selection); err != nil {
			return nil, err
		}
	}
	if err == nil && p.Archived {
		_, err = tx.Exec(ctx, "DELETE FROM pipeline_source WHERE project_id=$1 AND pipeline_id=$2", id, pid)
	}
	return p, pipelineConflict(err)
}
