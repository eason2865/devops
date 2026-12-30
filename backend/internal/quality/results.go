package quality

import (
	"errors"
	"net/http"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type testSummary struct {
	PipelineSnapshot
	ID         int64     `json:"id,string"`
	RunID      int64     `json:"run_id,string"`
	Stage      string    `json:"stage"`
	TaskName   string    `json:"task_name,omitempty"`
	TaskStatus string    `json:"task_status"`
	CreatedAt  time.Time `json:"created_at"`
	Total      int       `json:"total"`
	Failed     int       `json:"failed"`
	Errors     int       `json:"errors"`
	Skipped    int       `json:"skipped"`
	DurationMS int64     `json:"duration_ms"`
}

type testDetails struct {
	testSummary
	Cases []struct {
		Name       string `json:"name"`
		Suite      string `json:"suite"`
		Status     string `json:"status"`
		DurationMS int64  `json:"duration_ms"`
	} `json:"cases"`
}

// Match the active attempt even after a failure. A failed run may have no ZIP.
// The list never fetches the larger case arrays.
const taskName = "coalesce(b.task_options->c.stage->>'name','')"

// A nonzero exit can fail the task even if every recorded case passed.
// The report and terminal task status are persisted by the same transaction.
const testFields = "SELECT c.id,c.run_id,c.stage," + taskName + `,
    coalesce(b.stage_status->>c.stage,'unknown'),c.created_at,c.total,c.failed,c.errors,c.skipped,c.duration_ms,` + PipelineSQL
const testFrom = ` FROM build_test_report c JOIN build_run b
	ON (b.project_id,b.id,b.attempt) = (c.project_id,c.run_id,c.attempt)`

func (s *testSummary) scan(row pgx.Row, extra ...any) error {
	fields := []any{&s.ID, &s.RunID, &s.Stage, &s.TaskName, &s.TaskStatus, &s.CreatedAt, &s.Total, &s.Failed, &s.Errors, &s.Skipped, &s.DurationMS, &s.PipelineSnapshot}
	err := row.Scan(append(fields, extra...)...)
	s.CreatedAt = s.CreatedAt.UTC()
	return err
}

func listTestReports(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	return reportPage(r, tx, actor, testFields+testFrom, "c.stage,"+taskName, func(row pgx.CollectableRow) (testSummary, error) {
		var summary testSummary
		err := summary.scan(row)
		return summary, err
	}, func(s testSummary) int64 { return s.ID })
}

func getTestReport(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := authorize(r, tx, actor); err != nil {
		return nil, err
	}
	id, ok := positive(r.PathValue("report"))
	if !ok {
		return nil, api.Fail(400, "invalid_id", "资源编号格式无效")
	}
	var report testDetails
	row := tx.QueryRow(r.Context(), testFields+",c.cases"+testFrom+" WHERE c.project_id=$1 AND c.id=$2", r.PathValue("id"), id)
	err := report.scan(row, &report.Cases)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "测试报告不存在或不可见")
	}
	return report, err
}
