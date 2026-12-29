// Package insights exposes read-only audit events and project build statistics.
package insights

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/services", services)
	api.Handle(m, "GET /api/admin/services", services)
	api.Handle(m, "GET /api/audit_events", auditEvents)
	api.Handle(m, "GET /api/projects/{id}/monitor", monitor)
}

type event struct {
	ID        string    `json:"id"`
	ActorID   string    `json:"actor_id"`
	ActorName string    `json:"actor_name"`
	Operation string    `json:"operation"`
	Status    int       `json:"status"`
	RequestID string    `json:"request_id"`
	CreatedAt time.Time `json:"created_at"`
}

func auditEvents(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if !actor.Admin {
		return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
	}
	const perPage = 20
	var before *int64
	if values, ok := r.URL.Query()["cursor"]; ok {
		n, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil || n <= 0 || len(values) != 1 || strconv.FormatInt(n, 10) != values[0] {
			return nil, api.Fail(422, "invalid_cursor", "分页游标无效")
		}
		before = &n
	}
	values := r.URL.Query()
	q := strings.TrimSpace(values.Get("q"))
	method, status := values.Get("method"), values.Get("status")
	invalid := api.Fail(422, "invalid_query", "请检查审计搜索条件")
	for _, field := range []string{"q", "method", "status", "since"} {
		if len(values[field]) > 1 {
			return nil, invalid
		}
	}
	if utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return nil, invalid
	}
	switch method {
	case "", "GET", "POST", "PATCH", "DELETE":
	default:
		return nil, invalid
	}
	switch status {
	case "", "2xx", "3xx", "4xx", "5xx":
	default:
		return nil, invalid
	}
	var since *time.Time
	if v := values.Get("since"); v != "" {
		t, e := time.Parse(time.RFC3339, v)
		if e != nil || t.Year() < 1 {
			return nil, invalid
		}
		since = &t
	}
	rows, err := tx.Query(r.Context(), `SELECT a.id::text,a.actor_id::text,p.display_name,a.operation,a.status,a.request_id,a.created_at
        FROM audit_event a JOIN principal p ON p.id=a.actor_id
        WHERE ($1::bigint IS NULL OR a.id<$1)
          AND ($3='' OR strpos(lower(a.operation),lower($3))>0
              OR strpos(lower(a.request_id),lower($3))>0
              OR strpos(lower(p.display_name),lower($3))>0
              OR a.actor_id::text=$3 OR '#'||a.actor_id::text=$3 OR a.status::text=$3)
          AND ($4='' OR split_part(a.operation,' ',1)=$4)
          AND ($5='' OR (a.status/100)::text||'xx'=$5)
          AND ($6::timestamptz IS NULL OR a.created_at>=$6)
        ORDER BY a.id DESC LIMIT $2`, before, perPage+1, q, method, status, since)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[event])
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].CreatedAt = items[i].CreatedAt.UTC()
	}
	next := ""
	if len(items) > perPage {
		items = items[:perPage]
		next = items[perPage-1].ID
	}
	return api.Page(items, next), nil
}

type summary struct {
	WindowHours       int       `json:"window_hours"`
	WindowStart       time.Time `json:"window_start"`
	AsOf              time.Time `json:"as_of"`
	Total             int64     `json:"total"`
	Succeeded         int64     `json:"succeeded"`
	Failed            int64     `json:"failed"`
	Canceled          int64     `json:"canceled"`
	Pending           int64     `json:"pending"`
	Running           int64     `json:"running"`
	AverageDurationMS *int64    `json:"average_duration_ms"`
	GrafanaURL        string    `json:"grafana_url,omitempty"`
	OldestPendingAt   string    `json:"oldest_pending_at"`
}

func monitor(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	project := r.PathValue("id")
	var slug string
	if err := api.Require(r, tx, actor, "monitor.view"); err != nil {
		return nil, err
	}
	err := tx.QueryRow(r.Context(), "SELECT slug FROM project WHERE id=$1", project).Scan(&slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return nil, err
	}

	// Use one snapshot for both aggregates. The history index covers the
	// bounded window, while the queue index includes older unfinished jobs.
	result := summary{WindowHours: 24}
	var oldest *time.Time
	err = tx.QueryRow(r.Context(), `
        SELECT statement_timestamp(), recent.*, queue.*
        FROM (
            SELECT count(*), count(*) FILTER (WHERE status='succeeded'),
                   count(*) FILTER (WHERE status='failed'), count(*) FILTER (WHERE status='canceled'),
                   round(avg(extract(epoch FROM finished_at-created_at) * 1000)
                       FILTER (WHERE status IN ('succeeded','failed') AND finished_at >= created_at))::bigint
            FROM build_run WHERE project_id=$1
              AND created_at>=statement_timestamp()-interval '24 hours'
              AND created_at<=statement_timestamp()
        ) recent CROSS JOIN (
            SELECT count(*) FILTER (WHERE status='pending'), count(*) FILTER (WHERE status='running'),
                   min(created_at) FILTER (WHERE status='pending')
            FROM build_run WHERE project_id=$1 AND status IN ('pending','running')
        ) queue`, project).Scan(&result.AsOf, &result.Total, &result.Succeeded, &result.Failed, &result.Canceled, &result.AverageDurationMS, &result.Pending, &result.Running, &oldest)
	if err != nil {
		return nil, err
	}
	result.AsOf = result.AsOf.UTC()
	result.WindowStart = result.AsOf.Add(-time.Duration(result.WindowHours) * time.Hour)
	result.GrafanaURL = dashboardURL(os.Getenv("DEVOPS_GRAFANA_DASHBOARD_URL"), slug, result.WindowStart, result.AsOf)
	if oldest != nil {
		result.OldestPendingAt = oldest.UTC().Format(time.RFC3339Nano)
	}
	return result, nil
}

// Only build a link. The console never proxies Grafana or forwards credentials.
func dashboardURL(raw, project string, start, end time.Time) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	// Keep only non-secret dashboard context from the operator's configuration.
	q := u.Query()
	for key := range q {
		switch key {
		case "orgId", "var-application", "var-environment":
		default:
			q.Del(key)
		}
	}
	q.Set("var-project", project)
	q.Set("from", strconv.FormatInt(start.UnixMilli(), 10))
	q.Set("to", strconv.FormatInt(end.UnixMilli(), 10))
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String()
}
