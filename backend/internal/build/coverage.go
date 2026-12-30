package build

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Omission disables collection. An explicit zero still requires a valid report.
// Reject null rather than silently turning an existing gate off.
type coverageThreshold struct {
	enabled bool
	percent int
}

func (v *coverageThreshold) UnmarshalJSON(raw []byte) error {
	var value *int
	if json.Unmarshal(raw, &value) != nil || value == nil || *value < 0 || *value > 100 {
		return errors.New("min_coverage must be an integer between 0 and 100")
	}
	*v = coverageThreshold{true, *value}
	return nil
}

func (v coverageThreshold) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.percent)
}

// Jobs supply counts, never a threshold, percentage or gate decision.
type coverageReport struct {
	Format  string `json:"format"`
	Covered *int64 `json:"covered"`
	Total   int64  `json:"total"`
}

func (r *coverageReport) record(ctx context.Context, tx pgx.Tx, p progress, minimum *int64) error {
	if r == nil {
		if p.Status == "succeeded" && minimum != nil {
			return errors.New("missing coverage report")
		}
		return nil
	}
	invalid := errors.New("invalid coverage report")
	if minimum == nil || *minimum < 0 || *minimum > 100 || p.Status != "succeeded" && p.Status != "failed" ||
		r.Total < 1 || r.Total > 1_000_000_000 || r.Covered == nil || *r.Covered < 0 || *r.Covered > r.Total {
		return invalid
	}
	kind, _, _ := strings.Cut(p.Stage, ".")
	switch kind {
	case "unit", "nodetest":
		if r.Format != "lcov" {
			return invalid
		}
	case "gotest":
		if r.Format != "go" {
			return invalid
		}
	default:
		if !artifactProducer(kind) || r.Format != "go" && r.Format != "lcov" && r.Format != "cobertura" && r.Format != "jacoco" {
			return invalid
		}
	}
	covered, threshold := *r.Covered, *minimum
	if p.Status == "succeeded" && covered*100 < r.Total*threshold {
		return errors.New("coverage below task minimum")
	}
	_, err := tx.Exec(ctx, `INSERT INTO build_coverage_report
        (project_id,run_id,attempt,stage,min_coverage,format,covered,total)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, p.Project, p.Run, p.Attempt, p.Stage, threshold, r.Format, covered, r.Total)
	return err
}
