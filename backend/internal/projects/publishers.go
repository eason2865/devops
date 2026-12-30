package projects

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type publisherCandidate struct {
	ID      int64  `json:"id,string"`
	Name    string `json:"display_name"`
	Request bool   `json:"can_request"`
	Deploy  bool   `json:"can_deploy"`
}

func publishers(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	q, err := directoryQuery(r, tx, actor)
	if err != nil {
		return nil, err
	}
	return page(r, tx, 100, func(p publisherCandidate) int64 { return p.ID },
		"SELECT id,display_name,can_request,can_deploy FROM eligible_publishers($3)"+directoryFilter, positive(r.PathValue("id")), q)
}

type publisherInput struct {
	Publishers json.RawMessage `json:"publisher_ids"`
}

func invalidPublishers() error {
	return api.Fail(422, "invalid_publishers", "请检查发布人名单，至少一人能申请且一人能部署")
}

// A missing field preserves the existing list. Only [] clears the restriction.
func (in publisherInput) ids() ([]int64, error) {
	if in.Publishers == nil {
		return nil, nil
	}
	var ids []string
	if json.Unmarshal(in.Publishers, &ids) != nil || ids == nil {
		return nil, invalidPublishers()
	}
	return memberIDs(ids, invalidPublishers())
}

// Check the merged row while the transaction still owns it. A PATCH may change
// just one policy, and must never leave every requester obliged to self-approve.
func checkPublishers(ctx context.Context, tx pgx.Tx, project, id string, ids []int64) error {
	if _, err := tx.Exec(ctx, "SELECT require_publishers($1,$2)", positive(project), ids); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.ConstraintName == "publishers_unavailable" {
			return invalidPublishers()
		}
		return delivery.AdmissionError(err)
	}
	var feasible bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT FROM project_environment e JOIN eligible_publishers($1) p ON p.id=ANY(e.publisher_ids)
 WHERE e.project_id=$1 AND e.id=$2 AND p.can_request
   AND NOT (p.id=ANY(e.approver_ids) AND (e.approval_mode='all'
      OR (e.approval_mode='any' AND cardinality(e.approver_ids)=1)))
   AND NOT EXISTS(SELECT FROM jsonb_array_elements(e.approval_levels) step
     WHERE step->'approver_ids' ? p.id::text
       AND (step->>'mode'='all' OR jsonb_array_length(step->'approver_ids')=1))
 )`, project, id).Scan(&feasible)
	if err == nil && !feasible {
		return api.Fail(422, "publisher_review_conflict", "所有可申请的发布人均为必签人，请调整发布或审批名单")
	}
	return err
}
