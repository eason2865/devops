package release

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// A release plan coordinates independent requests. Each retains its own
// destination, reviewers, operator and recovery history.
type batch struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	CreatedBy string      `json:"created_by"`
	CreatedAt string      `json:"created_at"`
	Status    string      `json:"status"`
	Items     []batchItem `json:"items"`
}

type batchItem struct {
	ReleaseID       string `json:"release_id"`
	CDID            string `json:"cd_id"`
	CDName          string `json:"cd_name"`
	EnvironmentID   string `json:"environment_id"`
	EnvironmentName string `json:"environment_name"`
	Target          string `json:"target"`
	Wave            int    `json:"wave"`
	Approval        string `json:"approval"`
	State           string `json:"state"`
	RunID           string `json:"run_id,omitempty"`
	Image           string `json:"image,omitempty"`
}

func invalidBatch() error {
	return api.Fail(422, "invalid_batch", "请检查计划名称、批次和服务，每条 CD 和每个环境只能选择一次")
}

type batchInput struct {
	Name  string           `json:"name"`
	Waves [][]releaseInput `json:"waves"`
}

func (in *batchInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 || strings.ContainsAny(in.Name, "\u2028\u2029") {
		return invalidBatch()
	}
	lines, environments := map[string]bool{}, map[string]bool{}
	// Same-wave windows need not overlap, but every later wave must be
	// reachable after the latest opening time of the waves before it.
	var earliest int64
	for _, wave := range in.Waves {
		if len(wave) == 0 || len(lines)+len(wave) > 20 {
			return invalidBatch()
		}
		next := earliest
		for _, service := range wave {
			if !positiveID(service.CD) || !positiveID(service.EnvironmentID) || lines[service.CD] || environments[service.EnvironmentID] {
				return invalidBatch()
			}
			lines[service.CD] = true
			environments[service.EnvironmentID] = true
			start, end, err := parseWindow(service.DeployFrom, service.DeployUntil)
			if err != nil {
				return err
			}
			if start != nil {
				if end.Unix() <= earliest {
					return api.Fail(409, "batch_window_conflict", "后续批次的部署窗口早于前序批次，请调整时间")
				}
				next = max(next, start.Unix())
			}
		}
		earliest = next
	}
	if len(lines) < 2 {
		return invalidBatch()
	}
	return nil
}

func createBatch(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.CDRequestAccess(r, tx, a); err != nil {
		return nil, err
	}
	var body batchInput
	if err := api.Decode(r, &body); err != nil {
		return nil, err
	}
	if err := body.validate(); err != nil {
		return nil, err
	}
	var ids []string
	for _, wave := range body.Waves {
		for _, service := range wave {
			ids = append(ids, service.CD)
		}
	}
	if err := api.RequireCDRequests(r, tx, a, ids); err != nil {
		return nil, err
	}
	ctx, project := r.Context(), r.PathValue("id")
	// Two plans may list the same services in opposite order. Serialize
	// submissions before touching the pending-request uniqueness indexes.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock('release_batch'::regclass::oid::int, hashint8($1))", project); err != nil {
		return nil, err
	}
	var id int64
	if err := tx.QueryRow(ctx, "INSERT INTO release_batch(project_id,name,created_by) VALUES($1,$2,$3) RETURNING id", project, body.Name, a.ID).Scan(&id); err != nil {
		return nil, err
	}
	for i, items := range body.Waves {
		wave := i + 1
		for _, in := range items {
			if _, err := createRequest(r, tx, a, in, &id, &wave); err != nil {
				return nil, err
			}
		}
	}
	return readBatch(r, tx, strconv.FormatInt(id, 10))
}

func withdrawBatch(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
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
	project, id := r.PathValue("id"), r.PathValue("plan_id")
	var author int64
	err := tx.QueryRow(r.Context(), "SELECT created_by FROM release_batch WHERE project_id=$1 AND id=$2", project, id).Scan(&author)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, batchMissing()
	}
	if err != nil {
		return nil, err
	}
	if author != a.ID {
		return nil, api.Fail(403, "not_requester", "仅申请人可撤回发布申请")
	}
	// Leave every completed decision and any votes on partially reviewed
	// requests intact. A concurrently completed review wins its row lock.
	tag, err := tx.Exec(r.Context(), `UPDATE release_plan SET status='withdrawn',closed_at=clock_timestamp(),withdraw_reason=$3
 WHERE project_id=$1 AND batch_id=$2 AND status='pending' AND release_status(status,approval_deadline)='pending'`, project, id, in.Reason)
	if err != nil {
		return nil, decisionError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, alreadyClosed()
	}
	return readBatch(r, tx, id)
}

func batchMissing() error { return api.Fail(404, "not_found", "发布计划不存在或不可见") }

func getBatch(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "release.view"); err != nil {
		return nil, err
	}
	return readBatch(r, tx, r.PathValue("plan_id"))
}

func readBatch(r *http.Request, tx pgx.Tx, id string) (batch, error) {
	rows, err := batches(r, tx, " AND id=$2", []any{r.PathValue("id"), id})
	if err != nil {
		return batch{}, err
	}
	if len(rows) == 0 {
		return batch{}, batchMissing()
	}
	return rows[0], nil
}

func listBatches(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "release.view"); err != nil {
		return nil, err
	}
	var cursor *string
	if values := r.URL.Query()["cursor"]; len(values) > 0 {
		if len(values) != 1 || !positiveID(values[0]) {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		cursor = &values[0]
	}
	args := []any{r.PathValue("id"), cursor}
	search, err := api.RecordFilter(r, "id", "name", &args)
	if err != nil {
		return nil, err
	}
	plans, err := batches(r, tx, " AND ($2::bigint IS NULL OR id<$2)"+search, args)
	if err != nil {
		return nil, err
	}
	var next string
	if len(plans) > 20 {
		plans = plans[:20]
		next = plans[19].ID
	}
	return api.Page(plans, next), nil
}

// Limit the directory before loading services. A single statement gives
// every item the same view of approvals, receipts and the database clock.
func batches(r *http.Request, tx pgx.Tx, filter string, args []any) ([]batch, error) {
	rows, err := tx.Query(r.Context(), `WITH page AS MATERIALIZED (
 SELECT * FROM release_batch WHERE project_id=$1`+filter+` ORDER BY id DESC LIMIT 21)
 SELECT b.id::text,b.name,b.created_by::text,to_char(b.created_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 p.id::text,p.cd_id::text,p.cd_name,p.environment_id::text,p.environment_name,p.target,g.wave,
 release_status(p.status,p.approval_deadline),coalesce(p.run_id::text,''),coalesce(p.image,''),
 g.deployment,g.wave_ready,EXISTS(SELECT FROM production_claim c WHERE c.project_id=b.project_id AND c.release_id=p.id),
 coalesce(p.deploy_until<=statement_timestamp(),false)
 FROM page b CROSS JOIN LATERAL batch_progress(b.project_id,b.id) g
 JOIN LATERAL (SELECT * FROM release_plan q WHERE q.project_id=b.project_id AND q.id=g.item_id OFFSET 0) p ON true
 ORDER BY b.id DESC,g.wave,p.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]batch, 0)
	for rows.Next() {
		var info batch
		var item batchItem
		var open, claimed, closed bool
		if err = rows.Scan(&info.ID, &info.Name, &info.CreatedBy, &info.CreatedAt, &item.ReleaseID, &item.CDID, &item.CDName,
			&item.EnvironmentID, &item.EnvironmentName, &item.Target, &item.Wave, &item.Approval, &item.RunID, &item.Image,
			&item.State, &open, &claimed, &closed); err != nil {
			return nil, err
		}
		if len(result) == 0 || result[len(result)-1].ID != info.ID {
			result = append(result, info)
		}
		b := &result[len(result)-1]
		if item.State == "waiting" {
			switch {
			case item.Approval == "pending":
				item.State = "pending"
			case item.Approval != "approved":
				item.State = "blocked"
			case claimed:
				item.State = "started"
			case closed:
				item.State = "blocked"
			case open:
				item.State = "ready"
			}
		}
		b.Items = append(b.Items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range result {
		result[i].summarize()
	}
	return result, nil
}

func (b *batch) summarize() {
	completed := 0
	b.Status = "ready"
	for _, it := range b.Items {
		switch it.State {
		case "blocked", "failed", "rolled_back", "superseded":
			b.Status = "blocked"
			return
		case "pending":
			b.Status = "pending"
		case "started", "succeeded":
			if it.State == "succeeded" {
				completed++
			}
			b.Status = "running"
		}
	}
	if completed == len(b.Items) {
		b.Status = "succeeded"
	}
}
