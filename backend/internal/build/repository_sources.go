package build

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// A remote selection is a confirmed repository ref, never a caller-supplied URL.
type repositorySource struct {
	RepositoryID int64  `json:"repository_id,string"`
	Alias        string `json:"alias"`
	remoteRef
}

// Only the queue carries resolved URLs and revisions. Published snapshots
// reference the repository catalog and immutable Git object IDs instead.
type queuedSource struct {
	repositorySource
	URL     string `json:"url"`
	Version int64  `json:"version,string"`
}

type repositoryBinding struct {
	Pipeline     string `json:"pipeline_id"`
	RepositoryID int64  `json:"repository_id,string"`
	remoteRef
	SHA   string             `json:"archive_sha"`
	Extra []repositorySource `json:"extra_sources"`
}

func repositoryPipeline(id string) (int64, bool) {
	if id == "default" {
		return 0, true
	}
	n, err := strconv.ParseInt(id, 10, 64)
	return n, err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}

func readRepositoryBinding(ctx context.Context, tx pgx.Tx, project, pipeline int64) (*repositoryBinding, error) {
	b := repositoryBinding{Pipeline: "default"}
	sql := `SELECT repository_id,source_ref,git_commit,archive_sha,source_repositories FROM local_source WHERE project_id=$1 AND repository_id IS NOT NULL`
	args := []any{project}
	if pipeline != 0 {
		b.Pipeline = strconv.FormatInt(pipeline, 10)
		sql = `SELECT repository_id,source_ref,git_commit,archive_sha,source_repositories FROM pipeline_source WHERE project_id=$1 AND pipeline_id=$2`
		args = append(args, pipeline)
	}
	err := tx.QueryRow(ctx, sql, args...).Scan(&b.RepositoryID, &b.Ref, &b.Commit, &b.SHA, &b.Extra)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &b, err
}

func pinSources(ctx context.Context, tx pgx.Tx, project, primary int64, sources []repositorySource) ([]queuedSource, error) {
	if len(sources) > 8 {
		return nil, api.Fail(422, "invalid_input", "最多选择 8 个附加仓库")
	}
	seen := map[int64]bool{primary: true}
	slices.SortFunc(sources, func(a, b repositorySource) int { return strings.Compare(a.Alias, b.Alias) })
	for i, item := range sources {
		if item.RepositoryID <= 0 || seen[item.RepositoryID] || !sourceAlias.MatchString(item.Alias) ||
			i > 0 && sources[i-1].Alias == item.Alias || !item.remoteRef.valid() {
			return nil, api.Fail(422, "invalid_input", "请使用不同的仓库、唯一的合法别名和完整提交编号")
		}
		seen[item.RepositoryID] = true
	}
	if len(sources) == 0 {
		return []queuedSource{}, nil
	}
	rows, err := tx.Query(ctx, `SELECT r.id,s->>'alias',s->>'ref',s->>'commit',r.url,r.version
        FROM jsonb_array_elements($2::jsonb) s JOIN project_repository r ON r.id=(s->>'repository_id')::bigint
        WHERE r.project_id=$1 AND r.enabled AND r.state<>'pending'
        AND r.refs @> jsonb_build_array(jsonb_build_object('ref',s->>'ref','commit',s->>'commit'))
        ORDER BY s->>'alias' COLLATE "C"`, project, sources)
	if err != nil {
		return nil, err
	}
	pinned, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (queuedSource, error) {
		var p queuedSource
		err := row.Scan(&p.RepositoryID, &p.Alias, &p.Ref, &p.Commit, &p.URL, &p.Version)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	if len(pinned) != len(sources) {
		return nil, api.Fail(409, "ref_changed", "请检查附加仓库是否启用，并重新探测和选择引用")
	}
	return pinned, nil
}

// Project-level source changes only conflict with builds that actually
// inherit that source. A named override exclusively controls its own builds.
func sourceBusy(ctx context.Context, tx pgx.Tx, project, pipeline int64) (bool, error) {
	var busy bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM build_run b WHERE b.project_id=$1 AND status IN ('pending','running')
        AND CASE WHEN $2::bigint=0 THEN NOT EXISTS (
            SELECT FROM pipeline_source s WHERE s.project_id=b.project_id AND s.pipeline_id=b.pipeline_id)
        ELSE b.pipeline_id=$2 END)`, project, pipeline).Scan(&busy)
	return busy, err
}

type syncDestination struct {
	kind, sha string
	hasExtras bool
	options   taskOptions
}

// A pre-upgrade Worker only understands the project default. An opaque
// precondition outside the digest alphabet makes it fail closed if it
// claims a named or composite request during a rolling update.
func (dst syncDestination) precondition(pipeline int64, pins []queuedSource) string {
	if pipeline != 0 || len(pins) > 0 {
		return "scoped:" + dst.sha
	}
	return dst.sha
}

// A change to the project snapshot also affects every CI inheriting it.
// Read only distinct aliases instead of loading each pipeline's arguments.
func inheritedOptions(ctx context.Context, tx pgx.Tx, project int64, kind string) (taskOptions, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT value->>'source_alias'
        FROM (
          SELECT task_options FROM project_pipeline WHERE project_id=$1 AND kind=$2
          UNION ALL
          SELECT n.task_options FROM named_pipeline n
            WHERE n.project_id=$1 AND n.kind IN ($2,'archive') AND NOT n.archived AND n.source_request IS NULL
            AND NOT EXISTS (SELECT FROM pipeline_source s WHERE s.project_id=$1 AND s.pipeline_id=n.id)
        ) active, jsonb_each(active.task_options)
        WHERE coalesce(value->>'source_alias','')<>''`, project, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	aliases := taskOptions{}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		aliases[a] = taskOption{SourceAlias: a}
	}
	return aliases, rows.Err()
}

func syncTarget(ctx context.Context, tx pgx.Tx, project, pipeline int64, kind string) (syncDestination, error) {
	if pipeline == 0 {
		b, err := current(ctx, tx, project)
		if err != nil {
			return syncDestination{}, err
		}
		required, err := inheritedOptions(ctx, tx, project, kind)
		return syncDestination{kind: kind, sha: b.sha, hasExtras: len(b.extras) > 0, options: required}, err
	}
	var dst syncDestination
	err := tx.QueryRow(ctx, `SELECT p.kind,coalesce(s.archive_sha,''),coalesce(jsonb_array_length(s.extra_sources)>0,
          jsonb_typeof(p.source_request->'extra_sources')='array' AND p.source_request->'extra_sources'<>'[]'::jsonb,false),p.task_options
        FROM named_pipeline p LEFT JOIN pipeline_source s ON s.project_id=p.project_id AND s.pipeline_id=p.id
        WHERE p.project_id=$1 AND p.id=$2 AND NOT p.archived AND p.kind IN ('archive',$3)`, project, pipeline, kind).
		Scan(&dst.kind, &dst.sha, &dst.hasExtras, &dst.options)
	return dst, err
}

func revisionsOf(sources []queuedSource) []sourceRevision {
	revisions := make([]sourceRevision, len(sources))
	for i, src := range sources {
		revisions[i] = sourceRevision{Alias: src.Alias, Commit: src.Commit}
	}
	return revisions
}

// Check all references under the project binding lock, including a queued
// auxiliary source. Never allow a URL change to relabel a pinned commit.
func repositoryUsage(ctx context.Context, tx pgx.Tx, project, id int64) (pending, active bool, err error) {
	pin := []map[string]string{{"repository_id": strconv.FormatInt(id, 10)}}
	err = tx.QueryRow(ctx, `SELECT
        EXISTS(SELECT FROM project_repository WHERE project_id=$1 AND operation='sync' AND state='pending' AND requested_sources @> $3),
        EXISTS(SELECT FROM local_source WHERE project_id=$1 AND source_repositories @> $3)
        OR EXISTS(SELECT FROM pipeline_source WHERE project_id=$1 AND (repository_id=$2 OR source_repositories @> $3))`,
		project, id, pin).Scan(&pending, &active)
	return
}
