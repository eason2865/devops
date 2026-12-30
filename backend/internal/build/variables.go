package build

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type projectVariable struct {
	Name        string  `json:"name"`
	Value       *string `json:"value"`
	Description string  `json:"description"`
	Enabled     *bool   `json:"enabled"`
}

type projectVariables struct {
	Version string            `json:"version"`
	Items   []projectVariable `json:"items"`
}

func readVariables(ctx context.Context, tx pgx.Tx, project int64) (projectVariables, error) {
	var v projectVariables
	err := tx.QueryRow(ctx, "SELECT version::text,items FROM project_variables WHERE project_id=$1", project).Scan(&v.Version, &v.Items)
	if errors.Is(err, pgx.ErrNoRows) {
		return projectVariables{Version: "0", Items: []projectVariable{}}, nil
	}
	return v, err
}

func (v projectVariables) valid() bool {
	if !validNumber(v.Version, 0) || v.Items == nil || len(v.Items) > 16 {
		return false
	}
	seen := make(map[string]bool)
	for _, item := range v.Items {
		if seen[item.Name] || item.Enabled == nil || item.Value == nil ||
			!validParameter(item.Name, *item.Value) || utf8.RuneCountInString(item.Description) > 128 ||
			strings.IndexFunc(item.Description, unicode.IsControl) >= 0 || strings.ContainsAny(item.Description, "\u2028\u2029") {
			return false
		}
		seen[item.Name] = true
	}
	return true
}

// Materialize into a new map. The stored pipeline, previous runs, and other
// tasks retain their own settings. Explicit task parameters take precedence.
func (v projectVariables) freeze(stages []string, options taskOptions) (taskOptions, error) {
	defaults := make(map[string]string)
	for _, item := range v.Items {
		if *item.Enabled {
			defaults[item.Name] = *item.Value
		}
	}
	if len(defaults) == 0 {
		return options, nil
	}
	merged := make(taskOptions, len(stages))
	for _, id := range stages {
		task, configured := options[id]
		if !configured {
			task = taskOption{Name: id, Timeout: 900}
		}
		params := maps.Clone(defaults)
		maps.Copy(params, task.Parameters)
		task.Parameters = params
		merged[id] = task
	}
	if !merged.valid(stages) {
		return nil, api.Fail(409, "variables_conflict", "项目变量与任务参数合并后超出限额，请减少参数数量或长度")
	}
	return merged, nil
}

// Serialize both sides of the configuration check, including the first write
// when neither table has a row to lock. Source bindings use negative IDs.
func lockConfiguration(ctx context.Context, tx pgx.Tx, project int64) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", project)
	return err
}

func (o order) checkVariables(ctx context.Context, tx pgx.Tx, project int64) error {
	if err := lockConfiguration(ctx, tx, project); err != nil {
		return err
	}
	v, err := readVariables(ctx, tx, project)
	if err != nil {
		return err
	}
	_, err = v.freeze(o.Stages, o.TaskOptions)
	return err
}

func (v projectVariables) preflight(ctx context.Context, tx pgx.Tx, id int64) error {
	// Include unmodified defaults, which have no saved row yet.
	for _, template := range []string{"local-stack@1", "local-site@1", "local-archive@1"} {
		p := defaultPipeline(template)
		if _, err := v.freeze(p.Stages, p.TaskOptions); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT stages,task_options FROM project_pipeline WHERE project_id=$1
 UNION ALL SELECT stages,task_options FROM named_pipeline WHERE project_id=$1 AND NOT archived`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var stages []string
		var opts taskOptions
		if err = rows.Scan(&stages, &opts); err != nil {
			return err
		}
		if _, err = v.freeze(stages, opts); err != nil {
			return err
		}
	}
	return rows.Err()
}

func variables(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		return nil, api.Fail(400, "invalid_project", "项目编号无效")
	}
	access, err := api.ProjectGrants(ctx, tx, id, a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(access, "project.manage") && (r.Method != http.MethodGet || !grants(access).canView()) {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	if r.Method == http.MethodGet {
		return readVariables(ctx, tx, id)
	}
	var v projectVariables
	if err := api.Decode(r, &v); err != nil {
		return nil, err
	}
	if !v.valid() {
		return nil, api.Fail(422, "invalid_variables", "请检查变量名、重复项和内容格式")
	}
	if err := lockConfiguration(ctx, tx, id); err != nil {
		return nil, err
	}
	if err := v.preflight(ctx, tx, id); err != nil {
		return nil, err
	}
	// Keep a version even when deleting the last variable. An old form must
	// never be able to recreate defaults after another user cleared them.
	var row pgx.Row
	if v.Version == "0" {
		row = tx.QueryRow(ctx, "INSERT INTO project_variables(project_id,version,items) VALUES($1,1,$2) ON CONFLICT DO NOTHING RETURNING version::text", id, v.Items)
	} else {
		row = tx.QueryRow(ctx, "UPDATE project_variables SET version=version+1,items=$3 WHERE project_id=$1 AND version=$2 RETURNING version::text", id, v.Version, v.Items)
	}
	if err := row.Scan(&v.Version); errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "variables_changed", "数据已变化，请刷新后重新确认。")
	} else if err != nil {
		return nil, err
	}
	return v, nil
}
