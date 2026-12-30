package release

import (
	"errors"
	"net/http"
	"strings"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func alreadyClosed() error {
	return api.Fail(409, "already_reviewed", "申请已结束，请刷新")
}

// Both review and withdrawal can cross the deadline while waiting for locks.
func decisionResult(row pgx.Row) (plan, error) {
	p, err := scan(row)
	return p, decisionError(err)
}

func decisionError(err error) error {
	var dbErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &dbErr) && dbErr.ConstraintName == "release_closed") {
		return alreadyClosed()
	}
	return reviewError(err)
}

func withdraw(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "release.create"); err != nil {
		return nil, err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !valid(in.Reason) {
		return nil, api.Fail(422, "invalid_release", "撤回理由须为 1 至 500 个字符")
	}
	project, id := r.PathValue("id"), r.PathValue("release_id")
	var creator int64
	err := tx.QueryRow(r.Context(), `SELECT created_by FROM release_plan WHERE project_id=$1 AND id=$2 FOR UPDATE`, project, id).Scan(&creator)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "发布计划不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if creator != a.ID {
		return nil, api.Fail(403, "not_requester", "仅申请人可撤回发布申请")
	}
	return decisionResult(tx.QueryRow(r.Context(), `UPDATE release_plan
 SET status='withdrawn',closed_at=clock_timestamp(),withdraw_reason=$3
 WHERE project_id=$1 AND id=$2 AND status='pending' AND release_status(status,approval_deadline)='pending'
 RETURNING `+fields, project, id, in.Reason))
}
