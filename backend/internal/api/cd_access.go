package api

import (
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// A copy creates a new CD. Updates (including enable/disable) and their
// replays must also match the original CD's current editor list.
func CDWriteAccess(r *http.Request, tx pgx.Tx, a Actor) error {
	ctx, id := r.Context(), r.PathValue("id")
	if r.Method == http.MethodPost {
		return Require(r, tx, a, "pipeline.edit", "release.view")
	}
	if _, err := tx.Exec(ctx, "SELECT lock_cd_edit_access($1)", id); err != nil {
		return err
	}
	if err := Require(r, tx, a, "pipeline.edit", "release.view"); err != nil {
		return err
	}
	var allowed bool
	if err := tx.QueryRow(ctx, "SELECT cd_edit_allowed($1,$2,$3)", id, r.PathValue("cd_id"), a.ID).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return Fail(403, "cd_edit_forbidden", "当前账号不在此发布流水线的编辑名单中")
	}
	return nil
}

// Lock before reading roles. Hold one shared lock for all waves, so policy
// changes cannot split a plan across two different sets of permissions.
func CDRequestAccess(r *http.Request, tx pgx.Tx, a Actor) error {
	if _, err := tx.Exec(r.Context(), "SELECT lock_cd_request_access($1)", r.PathValue("id")); err != nil {
		return err
	}
	return Require(r, tx, a, "release.create", "release.view")
}

// RequireCDRequests checks validated, named CD IDs under CDRequestAccess.
// Check all services before reserving the first destination.
func RequireCDRequests(r *http.Request, tx pgx.Tx, a Actor, ids []string) error {
	var allowed bool
	err := tx.QueryRow(r.Context(), `SELECT NOT EXISTS (
        SELECT FROM unnest($2::text[]) AS line(id) WHERE NOT cd_request_allowed($1,line.id::bigint,$3)
    )`, r.PathValue("id"), ids, a.ID).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return Fail(403, "cd_request_forbidden", "当前账号不在所选发布流水线的申请名单中")
	}
	return nil
}

// Read the resolved targets from the successful receipt after the input hash
// matches. A withdrawal is a separate action and stays available to its author.
func requireCDReplay(r *http.Request, tx pgx.Tx, a Actor, result json.RawMessage) error {
	var receipt struct {
		ID    string `json:"cd_id"`
		Items []struct {
			ID string `json:"cd_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(result, &receipt); err != nil {
		return err
	}
	if r.Pattern == "POST /api/projects/{id}/releases" {
		if receipt.ID == "default" {
			return nil
		}
		if receipt.ID != "" {
			return RequireCDRequests(r, tx, a, []string{receipt.ID})
		}
	} else if len(receipt.Items) > 0 {
		ids := make([]string, len(receipt.Items))
		for i, item := range receipt.Items {
			ids[i] = item.ID
		}
		return RequireCDRequests(r, tx, a, ids)
	}
	return Fail(403, "forbidden", "无法复核发布申请权限")
}
