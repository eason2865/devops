package build

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// The caller holds the shared project binding lock from current(). Load only
// one override for dispatch, or the active overrides once for a run list.
func (b binding) withSources(ctx context.Context, tx pgx.Tx, project int64, pipelineID string) (binding, error) {
	if pipelineID == "default" {
		return b, nil
	}
	query := `SELECT pipeline_id::text,kind,git_commit,archive_sha,extra_sources FROM pipeline_source WHERE project_id=$1`
	args := []any{project}
	if pipelineID != "" {
		query += " AND pipeline_id=$2"
		args = append(args, pipelineID)
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return binding{}, err
	}
	defer rows.Close()
	b.overrides = make(map[string]binding)
	for rows.Next() {
		var id, kind, commit string
		var src binding
		if err := rows.Scan(&id, &kind, &commit, &src.sha, &src.extras); err != nil {
			return binding{}, err
		}
		src.input = input{Template: "local-" + kind + "@1", Source: "git@" + commit}
		b.overrides[id] = src
	}
	return b, rows.Err()
}

func (b binding) forPipeline(pid, template string) binding {
	if src, ok := b.overrides[pid]; ok {
		return src
	}
	// An archive CI can reuse the project's Git tree without inheriting
	// the release template. It must never turn into a deployable build.
	if pid != "" && pid != "default" && template == "local-archive@1" && b.bound() {
		b.Template = template
	}
	return b
}

func (opts taskOptions) available(extras []sourceRevision) bool {
	for _, opt := range opts {
		if opt.SourceAlias == "" {
			continue
		}
		found := false
		for _, rev := range extras {
			if rev.Alias == opt.SourceAlias {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func missingAlias() error {
	return api.Fail(409, "source_alias_missing", "任务引用的附加仓库不存在，请检查源码配置")
}

func checkSourceIdle(ctx context.Context, tx pgx.Tx, project int64, pid string) error {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM build_run WHERE project_id=$1 AND pipeline_id=$2 AND status IN ('pending','running'))
		OR EXISTS(SELECT FROM project_repository WHERE project_id=$1 AND requested_pipeline_id=$2 AND state='pending' AND operation='sync')`, project, pid).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return api.Fail(409, "source_busy", "请等待当前流水线的构建或源码同步完成")
	}
	return nil
}

// Dropping an override is an explicit, versioned repository action. It must
// never strand a running Job or leave an unresolved task alias behind.
func inheritSource(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.Require(r, tx, actor, "project.manage"); err != nil {
		return nil, err
	}
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	pid := r.PathValue("pipeline_id")
	values := r.Header.Values("If-Match")
	if !validNumber(pid, 1) || len(values) != 1 || len(values[0]) != 66 || values[0][0] != '"' || values[0][65] != '"' || !sourceDigest.MatchString(values[0][1:65]) {
		return nil, api.Fail(422, "invalid_input", "请提供当前流水线源码摘要")
	}
	sha := values[0][1:65]
	ctx := r.Context()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -project); err != nil {
		return nil, err
	}
	if err := checkSourceIdle(ctx, tx, project, pid); err != nil {
		return nil, err
	}
	src, err := current(ctx, tx, project)
	if err != nil {
		return nil, err
	}
	var opts taskOptions
	err = tx.QueryRow(ctx, `SELECT task_options FROM named_pipeline WHERE project_id=$1 AND id=$2 AND NOT archived AND kind IN ($3,'archive')`, project, pid, defaultPipeline(src.Template).Kind).Scan(&opts)
	if errors.Is(err, pgx.ErrNoRows) || !src.bound() {
		return nil, pipelineChanged()
	}
	if err != nil {
		return nil, err
	}
	if !opts.available(src.extras) {
		return nil, missingAlias()
	}
	rows, err := tx.Exec(ctx, "DELETE FROM pipeline_source WHERE project_id=$1 AND pipeline_id=$2 AND archive_sha=$3", project, pid, sha)
	if err != nil {
		return nil, err
	}
	if rows.RowsAffected() != 1 {
		return nil, api.Fail(409, "source_changed", "源码版本已变更，请刷新后重新选择")
	}
	return nil, nil
}
