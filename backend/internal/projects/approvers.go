package projects

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type approver struct {
	ID   int64  `json:"id,string"`
	Name string `json:"display_name"`
}

// Expose eligible project members to environment editors only. The directory
// itself is not part of the bearer API.
func approvers(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.Require(r, tx, actor, "project.manage"); err != nil {
		return nil, err
	}
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	if len(query["q"]) > 1 || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return nil, api.Fail(422, "invalid_query", "请检查请求字段与格式")
	}
	return page(r, tx, 100, func(a approver) int64 { return a.ID }, `
        SELECT id,display_name FROM eligible_approvers($3)
        WHERE ($1::bigint IS NULL OR id<$1)
          AND CASE WHEN $4 ~ '^#[0-9]+$' THEN '#'||id::text=$4
                   ELSE strpos(lower(display_name),lower($4))>0 OR id::text=$4 END
        ORDER BY id DESC LIMIT $2`, positive(r.PathValue("id")), q)
}

type environmentRow struct {
	inventoryRow
	ApprovalMode string     `json:"approval_mode"`
	Approvers    []approver `json:"approvers"`
}

// Omitting both fields in an older client must preserve the entire policy.
// Reject partial or null input instead of clearing a protected environment.
type approvalInput struct {
	Mode json.RawMessage `json:"approval_mode"`
	IDs  json.RawMessage `json:"approver_ids"`
}

func (in approvalInput) resolve(ctx context.Context, tx pgx.Tx, project int64) (string, []int64, error) {
	if in.Mode == nil && in.IDs == nil {
		return "", nil, nil
	}
	invalid := api.Fail(422, "invalid_approvers", "请检查审批方式并选择具有审批权限的项目成员")
	var mode string
	var ids []string
	if json.Unmarshal(in.Mode, &mode) != nil || json.Unmarshal(in.IDs, &ids) != nil || ids == nil ||
		(mode != "project" && mode != "any" && mode != "all") || (mode == "project") != (len(ids) == 0) || len(ids) > 20 {
		return "", nil, invalid
	}
	members := make([]int64, len(ids))
	for i, id := range ids {
		members[i] = positive(id)
		if members[i] == 0 {
			return "", nil, invalid
		}
	}
	if len(members) > 0 {
		// Hold membership, account and role locks until the environment is saved.
		// The eligibility count also rejects repeated IDs.
		_, err := tx.Exec(ctx, "SELECT require_approvers($1,$2)", project, members)
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			if pg.ConstraintName == "approvers_unavailable" {
				return "", nil, invalid
			}
			if pg.Code == "55P03" {
				return "", nil, api.Fail(409, "release_busy", "审批权限正在变更，请刷新后重试")
			}
		}
		if err != nil {
			return "", nil, err
		}
	}
	return mode, members, nil
}
