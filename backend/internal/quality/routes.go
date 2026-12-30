// Package quality serves CI test and coverage results and checks stored artifacts without executing them.
package quality

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/checks", list)
	api.Handle(m, "POST /api/projects/{id}/checks", create)
	api.Handle(m, "GET /api/projects/{id}/test_reports", listTestReports)
	api.Handle(m, "GET /api/projects/{id}/test_reports/{report}", getTestReport)
	api.Handle(m, "GET /api/projects/{id}/coverage_reports", listCoverageReports)
}

type report struct {
	PipelineSnapshot
	Format    string    `json:"format,omitempty"`
	ID        int64     `json:"id,string"`
	RunID     int64     `json:"run_id,string"`
	CreatedBy int64     `json:"created_by,string"`
	CreatedAt time.Time `json:"created_at"`
	Digest    string    `json:"artifact_digest"`
	DigestOK  bool      `json:"digest_ok"`
	ArchiveOK bool      `json:"archive_ok"`
	HTMLOK    bool      `json:"html_ok"`
}

const formatSQL = "CASE WHEN b.template_ref='local-archive@1' THEN 'binary' ELSE '' END,"

const fields = "c.id,c.run_id,c.created_by,c.created_at,c.artifact_digest,c.digest_ok,c.archive_ok,c.html_ok," + formatSQL + PipelineSQL

func authorize(r *http.Request, tx pgx.Tx, actor api.Actor) error {
	if r.Method == http.MethodPost {
		return api.Require(r, tx, actor, "checks.run")
	}
	return api.Require(r, tx, actor, "checks.view")
}

func positive(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

func list(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	const query = "SELECT " + fields + ` FROM artifact_check c JOIN build_run b ON b.project_id=c.project_id AND b.id=c.run_id`
	return reportPage(r, tx, actor, query, "c.artifact_digest", func(row pgx.CollectableRow) (report, error) {
		var x report
		err := row.Scan(&x.ID, &x.RunID, &x.CreatedBy, &x.CreatedAt, &x.Digest, &x.DigestOK, &x.ArchiveOK, &x.HTMLOK, &x.Format, &x.PipelineSnapshot)
		x.CreatedAt = x.CreatedAt.UTC()
		return x, err
	}, func(x report) int64 { return x.ID })
}

// Report lists use the report ID as a cursor, but # searches target
// the build number, even when a build produced multiple task reports.
func reportPage[T any](r *http.Request, tx pgx.Tx, actor api.Actor, query, searchField string, scan pgx.RowToFunc[T], key func(T) int64) (any, error) {
	if err := authorize(r, tx, actor); err != nil {
		return nil, err
	}
	var before *int64
	if values, ok := r.URL.Query()["cursor"]; ok {
		id, valid := positive(values[0])
		if !valid || len(values) != 1 {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		before = &id
	}
	filter, err := LineFilter(r, "pipeline_id")
	if err != nil {
		return nil, err
	}
	const size = 20
	args := []any{r.PathValue("id"), before, size + 1, filter}
	search, err := api.RecordFilter(r, "c.run_id", "c.id,b.pipeline_name,b.template_ref,b.source_ref,"+searchField, &args)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), query+`
        WHERE c.project_id=$1 AND ($2::bigint IS NULL OR c.id<$2)
            AND ($4='' OR coalesce(b.pipeline_id::text,'default')=$4)
        `+search+` ORDER BY c.id DESC LIMIT $3`, args...)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > size {
		items = items[:size]
		next = strconv.FormatInt(key(items[size-1]), 10)
	}
	return api.Page(items, next), nil
}

func create(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := authorize(r, tx, actor); err != nil {
		return nil, err
	}
	var in struct {
		RunID string `json:"run_id"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	id, valid := positive(in.RunID)
	if !valid {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	project := r.PathValue("id")
	var data []byte
	result := report{RunID: id, CreatedBy: actor.ID}
	// Never transfer an oversized blob. Keep the expected digest and record
	// an unsuccessful check even if the payload is too large to inspect.
	err := tx.QueryRow(r.Context(), `SELECT artifact_digest,
        CASE WHEN octet_length(artifact) BETWEEN 1 AND $3 THEN artifact END,`+formatSQL+PipelineSQL+`
        FROM build_run b WHERE project_id=$1 AND id=$2 AND status='succeeded' FOR NO KEY UPDATE`,
		project, id, maxArchive).Scan(&result.Digest, &data, &result.Format, &result.PipelineSnapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "制品不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	result.inspect(data)
	err = tx.QueryRow(r.Context(), `INSERT INTO artifact_check
        (project_id,run_id,created_by,artifact_digest,digest_ok,archive_ok,html_ok)
        VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id,created_at`, project, id, actor.ID,
		result.Digest, result.DigestOK, result.ArchiveOK, result.HTMLOK).Scan(&result.ID, &result.CreatedAt)
	if err != nil {
		return nil, err
	}
	result.CreatedAt = result.CreatedAt.UTC()
	return result, nil
}
