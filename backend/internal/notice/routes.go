// Package notice serves a private inbox. Visibility is recomputed from current
// membership on every read, including reads used to write acknowledgement rows.
package notice

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/notices", list)
	api.Handle(m, "POST /api/notices/read", mark)
	api.Handle(m, "POST /api/announcements", publish)
	api.Handle(m, "DELETE /api/announcements/{notice_id}", withdraw)
	api.Handle(m, "POST /api/projects/{id}/announcements", publish)
	api.Handle(m, "DELETE /api/projects/{id}/announcements/{notice_id}", withdraw)
}

type item struct {
	Key         string    `json:"key"`
	Category    string    `json:"category"`
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	Format      string    `json:"format"`
	Status      string    `json:"status"`
	Action      string    `json:"action"`
	CreatedAt   time.Time `json:"created_at"`
	CanWithdraw bool      `json:"can_withdraw"`
	Read        bool      `json:"read"`
}

type scope struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type inbox struct {
	Items    []item  `json:"items"`
	Next     string  `json:"next_cursor"`
	Unread   int64   `json:"unread"`
	Projects []scope `json:"managed_projects"`
}

// Keep one visibility rule for counts, pages and acknowledgements. Fetch
// names and announcement bodies only for search or the current page, never when polling.
const feed = `
WITH membership AS (
 SELECT m.project_id, grants_for(m.roles) AS grants FROM member m
 WHERE m.principal_id=$1 AND NOT (SELECT is_admin FROM principal WHERE id=$1)
 UNION ALL
 SELECT p.id, ` + api.AllProjectPermissionsSQL + ` FROM project p
 WHERE (SELECT is_admin FROM principal WHERE id=$1)
), visible(category,id,project_id,status,action,at) AS (
 SELECT 'announcement',a.id,a.project_id,'','',a.created_at
 FROM announcement a WHERE a.withdrawn_at IS NULL AND a.project_id IS NULL
 UNION ALL
 SELECT 'announcement',a.id,a.project_id,'','',a.created_at
 FROM announcement a JOIN membership m USING(project_id)
 WHERE a.withdrawn_at IS NULL
 UNION ALL
 SELECT 'approval',p.id,p.project_id,p.status,'',p.created_at
 FROM release_plan p JOIN membership m USING(project_id)
 WHERE p.status='pending' AND release_status(p.status,p.approval_deadline)='pending'
 AND p.created_by<>$1 AND 'release.approve'=ANY(m.grants) AND 'release.view'=ANY(m.grants)
 AND waiting_for_vote(p.project_id,p.approval_mode,p.approvers,p.reviews,$1,p.approval_levels)
 UNION ALL
 SELECT 'review',p.id,p.project_id,release_status(p.status,p.approval_deadline),'',coalesce(p.reviewed_at,p.closed_at,p.approval_deadline)
 FROM release_plan p JOIN membership m USING(project_id)
 WHERE release_status(p.status,p.approval_deadline)<>'pending' AND p.created_by=$1 AND 'release.view'=ANY(m.grants)
 UNION ALL
 SELECT 'build',b.id,b.project_id,b.status,'',COALESCE(b.finished_at,b.created_at)
 FROM build_run b JOIN membership m USING(project_id)
 WHERE b.created_by=$1 AND 'pipeline.view'=ANY(m.grants) AND b.status IN ('succeeded','failed')
 UNION ALL
 SELECT 'deployment',d.id,d.project_id,d.status,d.action,d.created_at
 FROM deployment_record d JOIN membership m USING(project_id)
 WHERE d.created_by=$1 AND 'deployments.view'=ANY(m.grants)
 UNION ALL
 -- Restrict each relation independently so indexes can find participants.
 -- A reporter who was also the applicant or reviewer was included above.
 SELECT 'deployment',d.id,d.project_id,d.status,d.action,d.created_at
 FROM deployment_record d JOIN membership m USING(project_id)
 JOIN release_plan p ON p.id=d.release_id AND p.project_id=d.project_id
 WHERE d.created_by<>$1 AND (p.created_by=$1 OR p.reviewed_by=$1
    OR (jsonb_array_length(p.reviews)>1 AND
        jsonb_path_query_array(p.reviews,'$[*].reviewed_by') ? $1::bigint::text))
 AND 'deployments.view'=ANY(m.grants)
), messages AS (
 SELECT v.category||':'||v.id AS key, v.*, r.notice_key IS NOT NULL AS seen
 FROM visible v LEFT JOIN notice_read r ON r.principal_id=$1 AND r.notice_key=v.category||':'||v.id
)
`

func list(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	out := inbox{Items: []item{}, Projects: []scope{}}
	category := q.Get("category")
	search := strings.TrimSpace(q.Get("q"))
	if len(q["q"]) > 1 || utf8.RuneCountInString(search) > 100 || strings.ContainsRune(search, 0) || !utf8.ValidString(search) {
		return nil, api.Fail(400, "invalid_input", "请检查请求字段与格式")
	}
	if len(q["category"]) > 1 || !slices.Contains([]string{"", "unread", "announcement", "approval", "review", "build", "deployment"}, category) {
		return nil, api.Fail(400, "invalid_input", "请检查请求字段与格式")
	}
	var before *time.Time
	var key string
	if values, ok := q["cursor"]; ok {
		raw, k, valid := strings.Cut(values[0], "|")
		at, err := time.Parse(time.RFC3339Nano, raw)
		if len(values) != 1 || !valid || err != nil || k == "" || len(k) > 48 {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		before, key = &at, k
	}
	if values, ok := q["count_only"]; ok && (len(values) != 1 || (values[0] != "true" && values[0] != "false")) {
		return nil, api.Fail(400, "invalid_input", "请检查请求字段与格式")
	}
	if q.Get("count_only") == "true" {
		// A shared generic plan can scan every deployment when a few accounts
		// generate most of the traffic. Let PostgreSQL plan for this user.
		err := tx.QueryRow(ctx, feed+"SELECT count(*) FROM messages WHERE NOT seen",
			pgx.QueryExecModeExec, a.ID).Scan(&out.Unread)
		return map[string]any{"unread": out.Unread}, err
	}
	rows, err := tx.Query(ctx, `SELECT p.id::text,p.name FROM project p LEFT JOIN member m ON m.project_id=p.id AND m.principal_id=$1
 WHERE $2 OR 'announcement.manage'=ANY(grants_for(m.roles)) ORDER BY p.name,p.id`, a.ID, a.Admin)
	if err != nil {
		return nil, err
	}
	out.Projects, err = pgx.CollectRows(rows, pgx.RowToStructByPos[scope])
	if err != nil {
		return nil, err
	}

	const size = 20
	// Count across categories and return one snapshot even when the page is empty.
	query := feed + `, page AS (
 SELECT x.* FROM messages x
 WHERE ($3='' OR x.category=$3 OR ($3='unread' AND NOT x.seen))
 AND ($4::timestamptz IS NULL OR (x.at,x.key)<($4,$5))
 AND ($7::text='' OR strpos(lower(concat_ws(' ',x.category,'#'||x.id,x.status,x.action)),lower($7))>0
      OR EXISTS(SELECT 1 FROM project p WHERE p.id=x.project_id AND strpos(lower(p.name),lower($7))>0)
      OR (x.category='announcement' AND EXISTS(SELECT 1 FROM announcement a WHERE a.id=x.id
          AND strpos(lower(a.title||' '||a.body),lower($7))>0)))
 ORDER BY x.at DESC,x.key DESC LIMIT $6
 )
 SELECT n.unread,page.key,page.category,page.id::text,COALESCE(page.project_id::text,''),COALESCE(p.name,''),
 COALESCE(a.title,''),COALESCE(a.body,''),COALESCE(a.format,'plain'),page.status,page.action,page.at,
 page.category='announcement' AND ($2 OR COALESCE('announcement.manage'=ANY(m.grants),false)),page.seen
 FROM (SELECT count(*) AS unread FROM messages WHERE NOT seen) n LEFT JOIN page ON true
 LEFT JOIN membership m ON m.project_id=page.project_id
 LEFT JOIN project p ON p.id=page.project_id
 LEFT JOIN announcement a ON page.category='announcement' AND a.id=page.id
 ORDER BY page.at DESC,page.key DESC`
	rows, err = tx.Query(ctx, query, a.ID, a.Admin, category, before, key, size+1, search)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(out.Items) == size {
			last := out.Items[size-1]
			out.Next = last.CreatedAt.Format(time.RFC3339Nano) + "|" + last.Key
			break
		}
		var it item
		if rows.RawValues()[1] == nil {
			if err = rows.Scan(&out.Unread, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil); err != nil {
				return nil, err
			}
			break
		}
		err = rows.Scan(&out.Unread, &it.Key, &it.Category, &it.ID, &it.ProjectID, &it.ProjectName, &it.Title, &it.Body, &it.Format, &it.Status, &it.Action, &it.CreatedAt, &it.CanWithdraw, &it.Read)
		if err != nil {
			return nil, err
		}
		it.CreatedAt = it.CreatedAt.UTC()
		out.Items = append(out.Items, it)
	}
	return out, rows.Err()
}

func mark(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	var in struct {
		Key string `json:"key"`
		All bool   `json:"all"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.All == (in.Key != "") || len(in.Key) > 48 || strings.ContainsRune(in.Key, 0) {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	// A single acknowledgement can use the source primary key. An empty
	// category is reserved for an explicit mark-all request.
	missing := api.Fail(404, "not_found", "请求的资源不存在或不可见。")
	var category string
	var id int64
	if !in.All {
		var raw string
		category, raw, _ = strings.Cut(in.Key, ":")
		var err error
		id, err = strconv.ParseInt(raw, 10, 64)
		if category == "" || err != nil || id < 1 || strconv.FormatInt(id, 10) != raw {
			return nil, missing
		}
	}
	var visible bool
	var count int64
	err := tx.QueryRow(r.Context(), feed+`, selected AS (
 SELECT key,seen FROM messages WHERE $2='' OR (category=$2 AND id=$3)
 ), wrote AS (
 INSERT INTO notice_read(principal_id,notice_key) SELECT $1,key FROM selected WHERE NOT seen ORDER BY key
 ON CONFLICT DO NOTHING RETURNING 1)
 SELECT EXISTS(SELECT 1 FROM selected),count(*) FROM wrote`,
		pgx.QueryExecModeExec, a.ID, category, id).Scan(&visible, &count)
	if err != nil {
		return nil, err
	}
	if !visible && !in.All {
		return nil, missing
	}
	return map[string]int64{"updated": count}, nil
}

func scopeFor(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	id := r.PathValue("id")
	if id == "" {
		if !a.Admin {
			return nil, api.Fail(403, "forbidden", "当前账号没有操作权限。")
		}
		return nil, nil
	}
	return id, api.Require(r, tx, a, "announcement.manage")
}

func publish(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	scope, err := scopeFor(r, tx, a)
	if err != nil {
		return nil, err
	}
	in := struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Format string `json:"format"`
	}{Format: "plain"}
	if err = api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Title, in.Body = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if in.Format != "plain" && in.Format != "markdown" {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	if in.Title == "" || in.Body == "" || utf8.RuneCountInString(in.Title) > 100 || utf8.RuneCountInString(in.Body) > 2000 || strings.ContainsAny(in.Title, "\x00\n\r") || strings.ContainsRune(in.Body, 0) {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	var id string
	err = tx.QueryRow(r.Context(), `INSERT INTO announcement(project_id,created_by,title,body,format) VALUES($1,$2,$3,$4,$5) RETURNING id::text`, scope, a.ID, in.Title, in.Body, in.Format).Scan(&id)
	return map[string]string{"id": id}, err
}

func withdraw(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	scope, err := scopeFor(r, tx, a)
	if err != nil {
		return nil, err
	}
	raw := r.PathValue("notice_id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != raw {
		return nil, api.Fail(400, "invalid_id", "资源编号格式无效")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE announcement SET withdrawn_at=clock_timestamp()
 WHERE id=$1 AND project_id IS NOT DISTINCT FROM $2::bigint AND withdrawn_at IS NULL`, id, scope)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, api.Fail(404, "not_found", "请求的资源不存在或不可见。")
	}
	return nil, nil
}
