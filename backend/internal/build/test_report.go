package build

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// Accept structured case data only, never XML, stack traces or test output.
// Treat inputs from the pod as untrusted even with a valid attempt token.
type taskTestReport struct {
	Cases                   []taskTestCase `json:"cases"`
	failed, errors, skipped int
	duration                int64
}

type taskTestCase struct {
	Name     string `json:"name"`
	Suite    string `json:"suite"`
	Status   string `json:"status"`
	Duration *int64 `json:"duration_ms"`
}

func canReportTests(kind string) bool {
	return artifactProducer(kind) || kind == "unit" || kind == "nodetest" || kind == "gotest"
}

func (r *taskTestReport) validate(c *controller, p progress) error {
	invalid := errors.New("invalid task test report")
	task, _, _ := strings.Cut(p.Stage, ".")
	if !canReportTests(task) ||
		p.Status != "succeeded" && p.Status != "failed" || len(r.Cases) == 0 || len(r.Cases) > 500 {
		return invalid
	}
	clean := func(s string) string {
		// Normalize Unicode whitespace before masking so a split Bearer
		// prefix cannot turn into a visible credential on one line.
		s = strings.Join(strings.Fields(s), " ")
		value := strings.TrimSpace(c.displayLog(p.jobKey, p.Attempt, []byte(s)))
		if utf8.RuneCountInString(value) > 200 {
			return "[redacted]"
		}
		return value
	}
	for i := range r.Cases {
		item := &r.Cases[i]
		if item.Duration == nil || *item.Duration < 0 || *item.Duration > 86400000 ||
			utf8.RuneCountInString(item.Name) > 200 || utf8.RuneCountInString(item.Suite) > 200 {
			return invalid
		}
		item.Name, item.Suite = clean(item.Name), clean(item.Suite)
		if item.Name == "" {
			return invalid
		}
		switch item.Status {
		case "failed":
			r.failed++
		case "error":
			r.errors++
		case "skipped":
			r.skipped++
		case "passed":
		default:
			return invalid
		}
		r.duration += *item.Duration
	}
	if p.Status == "succeeded" && r.failed+r.errors > 0 {
		return invalid
	}
	return nil
}

func (r *taskTestReport) save(ctx context.Context, tx pgx.Tx, p progress) error {
	_, err := tx.Exec(ctx, `INSERT INTO build_test_report
        (project_id,run_id,attempt,stage,total,failed,errors,skipped,duration_ms,cases)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		p.Project, p.Run, p.Attempt, p.Stage, len(r.Cases), r.failed, r.errors, r.skipped, r.duration, r.Cases)
	return err
}
