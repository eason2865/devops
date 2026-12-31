package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type approver struct {
	ID   int64  `json:"id,string"`
	Name string `json:"display_name"`
}

// Both environment directories are restricted to editors and never exposed
// to bearer clients. Search the full project before applying the page limit.
func directoryQuery(r *http.Request, tx pgx.Tx, actor api.Actor, additional ...string) (string, error) {
	if err := api.Require(r, tx, actor, "project.manage", additional...); err != nil {
		return "", err
	}
	query := r.URL.Query()
	q := strings.TrimSpace(query.Get("q"))
	if len(query["q"]) > 1 || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return "", api.Fail(422, "invalid_query", "请检查请求字段与格式")
	}
	return q, nil
}

const directoryFilter = `
        WHERE ($1::bigint IS NULL OR id<$1)
          AND CASE WHEN $4 ~ '^#[0-9]+$' THEN '#'||id::text=$4
                   ELSE strpos(lower(display_name),lower($4))>0 OR id::text=$4 END
        ORDER BY id DESC LIMIT $2`

func approvers(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	q, err := directoryQuery(r, tx, actor)
	if err != nil {
		return nil, err
	}
	return page(r, tx, 100, func(a approver) int64 { return a.ID },
		"SELECT id,display_name FROM eligible_approvers($3)"+directoryFilter, positive(r.PathValue("id")), q)
}

type environmentRow struct {
	inventoryRow
	Publishers     []approver               `json:"publishers"`
	ApprovalMode   string                   `json:"approval_mode"`
	Approvers      []approver               `json:"approvers"`
	ApprovalLevels []delivery.ApprovalLevel `json:"approval_levels"`
}

// Omitted policy fields preserve an existing environment. Explicit nulls,
// incomplete policies and mixing flat and sequential lists are errors.
type approvalInput struct {
	Mode   json.RawMessage `json:"approval_mode"`
	IDs    json.RawMessage `json:"approver_ids"`
	Levels json.RawMessage `json:"approval_levels"`
}

type environmentPolicy struct {
	mode   string
	ids    []int64
	levels []delivery.ApprovalLevel
}

func (in approvalInput) policy() (environmentPolicy, error) {
	var empty environmentPolicy
	if in.Mode == nil && in.IDs == nil && in.Levels == nil {
		return empty, nil
	}
	invalid := api.Fail(422, "invalid_approvers", "请检查审批方式并选择具有审批权限的项目成员")
	policy := environmentPolicy{levels: []delivery.ApprovalLevel{}}
	if json.Unmarshal(in.Mode, &policy.mode) != nil {
		return empty, invalid
	}
	var ids []string
	switch policy.mode {
	case "project", "any", "all":
		if in.Levels != nil || json.Unmarshal(in.IDs, &ids) != nil || ids == nil || (policy.mode == "project") != (len(ids) == 0) {
			return empty, invalid
		}
	case "sequential":
		d := json.NewDecoder(bytes.NewReader(in.Levels))
		d.DisallowUnknownFields()
		if in.IDs != nil || d.Decode(&policy.levels) != nil || len(policy.levels) < 2 || len(policy.levels) > 5 {
			return empty, invalid
		}
		for _, level := range policy.levels {
			if (level.Mode != "any" && level.Mode != "all") || len(level.ApproverIDs) == 0 {
				return empty, invalid
			}
			ids = append(ids, level.ApproverIDs...)
		}
	default:
		return empty, invalid
	}
	var err error
	policy.ids, err = memberIDs(ids, invalid)
	return policy, err
}

func memberIDs(ids []string, invalid error) ([]int64, error) {
	if len(ids) > 20 {
		return nil, invalid
	}
	result := make([]int64, len(ids))
	seen := make(map[int64]bool, len(ids))
	for i, id := range ids {
		n := positive(id)
		if n == 0 || seen[n] {
			return nil, invalid
		}
		seen[n] = true
		result[i] = n
	}
	return result, nil
}

func (in approvalInput) resolve(ctx context.Context, tx pgx.Tx, project int64) (environmentPolicy, error) {
	policy, err := in.policy()
	if err != nil || len(policy.ids) == 0 {
		return policy, err
	}
	// Keep membership, account and role checks valid until the edit commits.
	_, err = tx.Exec(ctx, "SELECT require_approvers($1,$2)", project, policy.ids)
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.ConstraintName == "approvers_unavailable" {
			err = api.Fail(422, "invalid_approvers", "请检查审批方式并选择具有审批权限的项目成员")
		}
		if pg.Code == "55P03" {
			err = api.Fail(409, "release_busy", "审批权限正在变更，请刷新后重试")
		}
	}
	return policy, err
}
