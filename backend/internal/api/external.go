package api

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"slices"
	"strings"
)

type externalKey struct{}

func IsExternal(r *http.Request) bool { return r.Context().Value(externalKey{}) != nil }

// The public transport shares business handlers and permission checks with
// the console. Never route tokens to bootstrap, session or management handlers.
func external(r *http.Request, m *http.ServeMux) *http.Request {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/openapi/") || r.URL.EscapedPath() != path || strings.Contains(path, "//") || strings.ContainsAny(path, ".%\\") || strings.HasSuffix(path, "/") {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(path, "/openapi/"), "/")
	read := r.Method == "GET"
	valid := read && len(parts) == 1 && (parts[0] == "projects" || parts[0] == "me")
	if len(parts) >= 2 && parts[0] == "projects" {
		if len(parts) == 2 {
			valid = read
		} else {
			switch parts[2] {
			case "resources":
				// Expose the operator probe only, never inventory or credential management.
				valid = len(parts) == 5 && parts[4] == "probe" && (read || r.Method == "POST")
			case "git", "environments", "test_reports", "coverage_reports":
				valid = read
			case "pipelines", "cd_pipelines":
				valid = read || r.Method == "POST" || r.Method == "PATCH"
			case "pipeline":
				valid = read || r.Method == "PATCH"
			case "runs", "build_options", "artifacts", "release_plans", "releases", "checks", "deployments", "monitor":
				valid = read || r.Method == "POST"
			}
		}
	}
	if !valid {
		return nil
	}
	req := r.Clone(context.WithValue(r.Context(), externalKey{}, path))
	req.URL.Path = "/api/" + strings.Join(parts, "/")
	req.Header.Del("Cookie")
	if _, pattern := m.Handler(req); pattern == "" {
		return nil
	}
	return req
}

type accessRule struct {
	ID      int64  `json:"id,string"`
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	Effect  string `json:"effect"`
}

func registerRules(m *http.ServeMux) {
	Handle(m, "GET /api/admin/access_rules", rules)
	Handle(m, "POST /api/admin/access_rules", rules)
	Handle(m, "DELETE /api/admin/access_rules/{rule_id}", rules)
}

func validPattern(pattern string) bool {
	if len(pattern) > 240 || !strings.HasPrefix(pattern, "/openapi/") {
		return false
	}
	parts := strings.Split(pattern[1:], "/")
	for i, p := range parts {
		if p == "*" || p == "**" && i == len(parts)-1 {
			continue
		}
		if p == "" || strings.Trim(p, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
			return false
		}
	}
	return true
}

// '*' consumes exactly one path segment. A final '**' also matches its parent.
// Deliberately no arbitrary regex, substring or query-string matching.
func matches(pattern, path string) bool {
	parts := strings.Split(path, "/")
	rule := strings.Split(pattern, "/")
	for i, p := range rule {
		if p == "**" {
			return true
		}
		if i >= len(parts) || p != "*" && p != parts[i] {
			return false
		}
	}
	return len(parts) == len(rule)
}

func checkRules(r *http.Request, tx pgx.Tx) error {
	// A multi-service operation must not circumvent a rule on the
	// corresponding individual release endpoints, even on a receipt replay.
	paths := []string{r.Context().Value(externalKey{}).(string)}
	missingPlan := false
	base := "/openapi/projects/" + r.PathValue("id") + "/releases"
	switch r.Pattern {
	case "GET /api/projects/{id}/release_plans", "GET /api/projects/{id}/release_plans/{plan_id}", "POST /api/projects/{id}/release_plans":
		paths = append(paths, base)
	case "POST /api/projects/{id}/release_plans/{plan_id}/withdraw":
		rows, err := tx.Query(r.Context(), "SELECT id::text FROM release_plan WHERE project_id=$1 AND batch_id=$2", r.PathValue("id"), r.PathValue("plan_id"))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		// Do not proceed to a later READ COMMITTED snapshot if a
		// concurrent submission has not yet published its member IDs.
		missingPlan = len(ids) == 0
		for _, id := range ids {
			paths = append(paths, base+"/"+id+"/withdraw")
		}
	}
	rows, err := tx.Query(r.Context(), "SELECT pattern,effect FROM access_rule WHERE method='*' OR method=$1", r.Method)
	if err != nil {
		return err
	}
	defer rows.Close()
	allowed := make([]bool, len(paths))
	deny := Fail(403, "external_denied", "该接口不允许令牌访问")

	for rows.Next() {
		var pattern, effect string
		if err = rows.Scan(&pattern, &effect); err != nil {
			return err
		}
		for i, path := range paths {
			if !matches(pattern, path) {
				continue
			}
			if effect == "deny" {
				return deny
			}
			allowed[i] = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if slices.Contains(allowed, false) {
		return deny
	}
	if missingPlan {
		return Fail(404, "not_found", "发布计划不存在或不可见")
	}
	return nil
}

func rules(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
	if !a.Admin {
		return nil, Fail(403, "forbidden", "需要平台管理权限")
	}
	ctx := r.Context()
	switch r.Method {
	case "DELETE":
		tag, err := tx.Exec(ctx, "DELETE FROM access_rule WHERE id=$1", r.PathValue("rule_id"))
		if err == nil && tag.RowsAffected() != 1 {
			return nil, Fail(404, "not_found", "接口规则不存在")
		}
		return nil, err
	case "POST":
		var in struct {
			Method  string `json:"method"`
			Pattern string `json:"pattern"`
			Effect  string `json:"effect"`
		}
		if err := Decode(r, &in); err != nil {
			return nil, err
		}
		if !slices.Contains([]string{"*", "GET", "POST", "PATCH", "DELETE"}, in.Method) || !validPattern(in.Pattern) || in.Effect != "allow" && in.Effect != "deny" {
			return nil, Fail(422, "invalid_rule", "请检查请求字段与格式")
		}
		rule := accessRule{Method: in.Method, Pattern: in.Pattern, Effect: in.Effect}
		err := tx.QueryRow(ctx, "INSERT INTO access_rule(method,pattern,effect,created_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING RETURNING id", in.Method, in.Pattern, in.Effect, a.ID).Scan(&rule.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, Fail(409, "duplicate_rule", "该规则已存在")
		}
		return rule, err
	default:
		rows, err := tx.Query(ctx, "SELECT id,method,pattern,effect FROM access_rule ORDER BY effect DESC,id DESC")
		if err != nil {
			return nil, err
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[accessRule])
		return Page(items, ""), err
	}
}
