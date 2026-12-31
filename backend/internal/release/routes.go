// Package release records approvals for immutable build artifacts. Approval
// never changes a deployment target or executes a shell command.
package release

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/quality"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func Register(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/release_plans", listBatches)
	api.Handle(m, "GET /api/projects/{id}/release_plans/{plan_id}", getBatch)
	api.Handle(m, "POST /api/projects/{id}/release_plans", createBatch)
	api.Handle(m, "POST /api/projects/{id}/release_plans/{plan_id}/withdraw", withdrawBatch)
	api.Handle(m, "GET /api/projects/{id}/cd_pipelines", cdList)
	api.Handle(m, "GET /api/projects/{id}/cd_pipelines/{cd_id}/images", images)
	api.Handle(m, "POST /api/projects/{id}/cd_pipelines", cdSave)
	api.Handle(m, "PATCH /api/projects/{id}/cd_pipelines/{cd_id}", cdSave)
	api.Handle(m, "GET /api/projects/{id}/releases/{release_id}/download", download)
	api.Handle(m, "GET /api/projects/{id}/releases", list)
	api.Handle(m, "POST /api/projects/{id}/releases", create)
	api.Handle(m, "POST /api/projects/{id}/releases/{release_id}/review", review)
	api.Handle(m, "POST /api/projects/{id}/releases/{release_id}/withdraw", withdraw)
}

type designatedMember struct {
	ID   string `json:"id"`
	Name string `json:"display_name"`
}

type environmentPolicy struct {
	ApprovalMode   string                   `json:"approval_mode"`
	Approvers      []designatedMember       `json:"approvers"`
	ApprovalLevels []delivery.ApprovalLevel `json:"approval_levels"`
	Publishers     []designatedMember       `json:"publishers"`
}

type vote struct {
	By       string `json:"reviewed_by"`
	At       string `json:"reviewed_at"`
	Decision string `json:"decision"`
	Note     string `json:"note"`
}

type plan struct {
	BatchID   *string `json:"release_plan_id,omitempty"`
	BatchName *string `json:"release_plan_name,omitempty"`
	Wave      *int    `json:"wave,omitempty"`
	WaveReady *bool   `json:"wave_ready,omitempty"`
	quality.PipelineSnapshot
	delivery.Snapshot
	environmentPolicy
	Ready          bool   `json:"cd_ready"`
	ID             string `json:"id"`
	Run            string `json:"run_id,omitempty"`
	Digest         string `json:"artifact_digest"`
	Target         string `json:"target"`
	Image          string `json:"image,omitempty"`
	Reason         string `json:"reason"`
	Creator        string `json:"created_by"`
	Created        string `json:"created_at"`
	Status         string `json:"status"`
	Deadline       string `json:"approval_deadline,omitempty"`
	DeployFrom     string `json:"deploy_from,omitempty"`
	DeployUntil    string `json:"deploy_until,omitempty"`
	Closed         string `json:"closed_at,omitempty"`
	WithdrawReason string `json:"withdraw_reason,omitempty"`
	Reviewer       string `json:"reviewed_by"`
	Reviewed       string `json:"reviewed_at"`
	Note           string `json:"review_note"`
	Reviews        []vote `json:"reviews"`
	Check          string `json:"check_status"`
}

const fields = `id::text,coalesce(run_id::text,''),artifact_digest,target,coalesce(image,''),reason,created_by::text,
 to_char(created_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),release_status(status,approval_deadline),
 coalesce(to_char(approval_deadline at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),''),
 coalesce(to_char(deploy_from at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),''),
 coalesce(to_char(deploy_until at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS"Z"'),''),
 coalesce(to_char((CASE WHEN release_status(status,approval_deadline)='expired' THEN approval_deadline ELSE closed_at END)
    at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),''),
 coalesce(withdraw_reason,''),
 coalesce(reviewed_by::text,''),coalesce(to_char(reviewed_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),''),review_note,
 approval_mode,approvers,approval_levels,publishers,reviews,
 CASE WHEN permit_id IS NOT NULL THEN
      CASE WHEN EXISTS(SELECT 1 FROM external_image_permit i WHERE i.id=release_plan.permit_id AND ` + delivery.PermitActive + `)
           THEN 'external' ELSE 'unavailable' END
 ELSE coalesce((SELECT ` + quality.BuildStatusSQL + ` FROM build_run
    WHERE build_run.project_id=release_plan.project_id AND build_run.id=release_plan.run_id
      AND build_run.artifact_digest=release_plan.artifact_digest AND build_run.status='succeeded'
      AND ` + quality.ReleasableSQL + `), 'unavailable') END,
    coalesce((SELECT ` + quality.PipelineSQL + ` FROM build_run b WHERE b.project_id=release_plan.project_id AND b.id=release_plan.run_id),'{}'::jsonb),
    ` + delivery.SnapshotSQL + `,CASE WHEN cd_id IS NULL THEN default_target_open(project_id,target)
    ELSE EXISTS(` + delivery.CurrentSQL + `) END,
    batch_id::text,(SELECT rb.name FROM release_batch rb WHERE rb.project_id=release_plan.project_id AND rb.id=release_plan.batch_id),
    batch_wave,CASE WHEN batch_id IS NOT NULL THEN batch_open(project_id,batch_id,batch_wave) END`

func scan(row pgx.Row) (plan, error) {
	var p plan
	err := row.Scan(&p.ID, &p.Run, &p.Digest, &p.Target, &p.Image, &p.Reason, &p.Creator, &p.Created, &p.Status, &p.Deadline,
		&p.DeployFrom, &p.DeployUntil, &p.Closed, &p.WithdrawReason,
		&p.Reviewer, &p.Reviewed, &p.Note, &p.ApprovalMode, &p.Approvers, &p.ApprovalLevels, &p.Publishers, &p.Reviews,
		&p.Check, &p.PipelineSnapshot, &p.Snapshot, &p.Ready, &p.BatchID, &p.BatchName, &p.Wave, &p.WaveReady)
	if p.ApprovalMode == "project" && p.Reviewer != "" {
		p.Reviews = []vote{{By: p.Reviewer, At: p.Reviewed, Decision: p.Status, Note: p.Note}}
	}
	return p, err
}

func list(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	filter, role := "", "release.view"
	view := r.URL.Query().Get("view")
	switch view {
	case "", "all":
	case "mine":
		filter = " AND created_by=$5"
	case "inbox":
		filter = ` AND created_by<>$5 AND status='pending' AND release_status(status,approval_deadline)='pending'
            AND waiting_for_vote(project_id,approval_mode,approvers,reviews,$5,approval_levels)`
		role = "release.approve"
	case "history":
		filter = " AND release_status(status,approval_deadline)<>'pending'"
	default:
		return nil, api.Fail(400, "invalid_view", "发布视图无效")
	}
	if err := api.Require(r, tx, a, role); err != nil {
		return nil, err
	}
	var cursor *int64
	if s := r.URL.Query().Get("cursor"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 || strconv.FormatInt(n, 10) != s {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		cursor = &n
	}
	cd, err := quality.LineFilter(r, "cd_id")
	if err != nil {
		return nil, err
	}
	ci, err := quality.LineFilter(r, "pipeline_id")
	if err != nil {
		return nil, err
	}
	filter += ` AND ($3='' OR coalesce(cd_id::text,'default')=$3)
        AND ($4='' OR EXISTS(SELECT 1 FROM build_run b WHERE b.project_id=release_plan.project_id AND b.id=release_plan.run_id AND coalesce(b.pipeline_id::text,'default')=$4))`
	args := []any{r.PathValue("id"), cursor, cd, ci}
	if view == "mine" || view == "inbox" {
		args = append(args, a.ID)
	}
	search, err := api.RecordFilter(r, "release_plan.id", "cd_name,environment_name,run_id,release_status(status,approval_deadline),target,rollout_strategy,reason,review_note,withdraw_reason,image,artifact_digest", &args)
	if err != nil {
		return nil, err
	}
	filter += search
	rows, err := tx.Query(r.Context(), "SELECT "+fields+" FROM release_plan WHERE project_id=$1 AND ($2::bigint IS NULL OR id<$2)"+filter+" ORDER BY release_plan.id DESC LIMIT 21", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]plan, 0, 20)
	next := ""
	for rows.Next() {
		if len(items) == 20 {
			next = items[19].ID
			break
		}
		p, e := scan(rows)
		if e != nil {
			return nil, e
		}
		items = append(items, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return api.Page(items, next), nil
}

func valid(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= 500 && !strings.ContainsRune(s, 0)
}

type releaseInput struct {
	Run                *string                    `json:"run_id"`
	Source             string                     `json:"source"`
	Permit             *string                    `json:"permit_id"`
	CD                 string                     `json:"cd_id"`
	CDVersion          string                     `json:"cd_version"`
	EnvironmentID      string                     `json:"environment_id"`
	EnvironmentVersion string                     `json:"environment_version"`
	Target             string                     `json:"target"`
	RolloutStrategy    delivery.RequestedStrategy `json:"rollout_strategy"`
	Image              *string                    `json:"image"`
	Reason             string                     `json:"reason"`
	Timeout            json.RawMessage            `json:"approval_timeout_minutes"`
	DeployFrom         json.RawMessage            `json:"deploy_from"`
	DeployUntil        json.RawMessage            `json:"deploy_until"`
}

func create(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.CDRequestAccess(r, tx, a); err != nil {
		return nil, err
	}
	var in releaseInput
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.CD != "" && in.CD != "default" {
		if !positiveID(in.CD) {
			return nil, api.Fail(422, "invalid_release", "请检查发布流水线编号")
		}
		if err := api.RequireCDRequests(r, tx, a, []string{in.CD}); err != nil {
			return nil, err
		}
	}
	return createRequest(r, tx, a, in, nil, nil)
}

// Standalone and multi-service submissions share the same release gates.
// The caller owns the transaction, authorization and idempotency key.
func createRequest(r *http.Request, tx pgx.Tx, a api.Actor, in releaseInput, batch *int64, wave *int) (plan, error) {
	from, until, err := parseWindow(in.DeployFrom, in.DeployUntil)
	if err != nil {
		return plan{}, err
	}
	var timeout *int
	if in.Timeout != nil {
		minutes, err := strconv.Atoi(string(in.Timeout))
		if err != nil || minutes < 1 || minutes > 43200 {
			return plan{}, api.Fail(422, "invalid_release", "审批时限须为 1 至 43200 的整数分钟")
		}
		timeout = &minutes
	}
	in.Reason = strings.TrimSpace(in.Reason)
	external := in.Source == "external"
	if !valid(in.Reason) || (in.Target != "staging" && in.Target != "production") ||
		(in.Target != "production" && in.RolloutStrategy != "") ||
		(in.Source != "" && in.Source != "build" && !external) ||
		(external && (in.Target != "production" || in.Run != nil || in.Permit == nil || !positiveID(*in.Permit) || !positiveID(in.CD) || in.Image == nil)) ||
		(!external && (in.Permit != nil || in.Run == nil || !positiveID(*in.Run))) {
		return plan{}, api.Fail(422, "invalid_release", "请检查制品来源、目标环境和发布理由")
	}
	var id *int64
	var digest string
	if !external {
		run, _ := strconv.ParseInt(*in.Run, 10, 64)
		id = &run
		digest, err = quality.RequirePassed(r.Context(), tx, r.PathValue("id"), run, "")
		if err != nil {
			return plan{}, err
		}
	}
	destination, err := resolveCD(r, tx, in.Target, in.CD, in.CDVersion, in.EnvironmentID, in.EnvironmentVersion, id)
	if err != nil {
		return plan{}, err
	}
	if in.Target == "production" {
		if !in.RolloutStrategy.Matches(destination.RolloutStrategy) {
			return plan{}, delivery.Changed()
		}
		if in.Image == nil || len(*in.Image) > 512 || strings.ContainsRune(*in.Image, 0) {
			return plan{}, api.Fail(422, "invalid_release", "请选择该构建已登记的生产镜像")
		}
		if external {
			digest, err = externalDigest(r, tx, *in.Permit, *in.Image, destination)
			if err != nil {
				return plan{}, err
			}
		} else {
			var registered bool
			if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM run_image
			WHERE project_id=$1 AND run_id=$2 AND image=$3)`, r.PathValue("id"), id, *in.Image).Scan(&registered); err != nil {
				return plan{}, err
			}
			if !registered {
				return plan{}, api.Fail(422, "invalid_release", "生产镜像与本项目构建不匹配")
			}
		}
	} else if in.Image != nil {
		return plan{}, api.Fail(422, "invalid_release", "预发布只使用构建制品")
	}
	// Let the partial unique indexes arbitrate concurrent submissions:
	// named destinations use the environment ID, default ones the target.
	p, err := scan(tx.QueryRow(r.Context(), `INSERT INTO release_plan(project_id,run_id,artifact_digest,target,reason,created_by,image,
 cd_id,cd_name,cd_version,environment_id,environment_name,environment_version,permit_id,cd_path,rollout_strategy,helm,created_at,approval_deadline,deploy_from,deploy_until,batch_id,batch_wave)
 VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'default')::bigint,$9,$10,NULLIF($11,'')::bigint,$12,$13,$14,COALESCE(NULLIF($15::jsonb,'null'),'[]'),NULLIF($16,''),$17,
 statement_timestamp(),least(statement_timestamp()+make_interval(mins=>$18::integer),$20::timestamptz),$19,$20,$21,$22)
 ON CONFLICT DO NOTHING RETURNING `+fields,
		r.PathValue("id"), id, digest, in.Target, in.Reason, a.ID, in.Image, destination.CDID, destination.CDName, destination.CDVersion, destination.EnvironmentID, destination.EnvironmentName, destination.EnvironmentVersion, in.Permit, destination.Path, destination.RolloutStrategy, destination.Helm, timeout, from, until, batch, wave))
	if errors.Is(err, pgx.ErrNoRows) {
		return plan{}, api.Fail(409, "duplicate_plan", "该制品在此环境已有待审批计划")
	}
	return p, reviewError(err)
}

func reviewError(err error) error {
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) {
		switch dbErr.ConstraintName {
		case "deployment_window":
			return invalidWindow()
		case "review_environment_changed":
			return delivery.Changed()
		case "approvers_unavailable":
			return api.Fail(409, "approvers_unavailable", "指定审批人不可用，请检查环境审批设置及成员权限")
		case "not_designated":
			return notDesignated()
		case "already_voted":
			return alreadyVoted()
		case "inactive_approval_level":
			return inactiveLevel()
		}
	}
	return delivery.AdmissionError(err)
}

func notDesignated() error {
	return api.Fail(403, "not_designated", "你不是该申请的指定审批人")
}

func alreadyVoted() error {
	return api.Fail(409, "already_voted", "你已审核此申请，请刷新")
}

func inactiveLevel() error {
	return api.Fail(409, "inactive_approval_level", "当前审批级别不由你审核，请刷新后查看进度")
}

func review(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "release.approve"); err != nil {
		return nil, err
	}
	var in struct {
		Decision        string                     `json:"decision"`
		Note            string                     `json:"note"`
		RolloutStrategy delivery.RequestedStrategy `json:"rollout_strategy"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Note = strings.TrimSpace(in.Note)
	if !valid(in.Note) || (in.Decision != "approved" && in.Decision != "rejected") {
		return nil, api.Fail(422, "invalid_review", "请检查审批结论和审批意见")
	}
	project, id := r.PathValue("id"), r.PathValue("release_id")
	// Lock the pending decision first so concurrent reviewers cannot overwrite each other.
	var creator int64
	var run, permit *int64
	var state, digest string
	var unbound, designated, voted, active bool
	var strategy string
	err := tx.QueryRow(r.Context(), `SELECT created_by,release_status(status,approval_deadline),run_id,permit_id,artifact_digest,target='production' AND image IS NULL,
        coalesce(rollout_strategy,''),
        approval_mode='project' OR approvers @> jsonb_build_array(jsonb_build_object('id',$3::bigint::text)),
        reviews @> jsonb_build_array(jsonb_build_object('reviewed_by',$3::bigint::text)),
        approval_mode<>'sequential' OR coalesce(active_approval_level(approval_levels,reviews)->'approver_ids' ? $3::bigint::text,false)
        FROM release_plan WHERE project_id=$1 AND id=$2 FOR UPDATE`, project, id, a.ID).
		Scan(&creator, &state, &run, &permit, &digest, &unbound, &strategy, &designated, &voted, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "发布计划不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if creator == a.ID {
		return nil, api.Fail(403, "self_review", "不能审批本人提交的计划")
	}
	if !designated {
		return nil, notDesignated()
	}
	if state != "pending" {
		return nil, alreadyClosed()
	}
	if voted {
		return nil, alreadyVoted()
	}
	if !active {
		return nil, inactiveLevel()
	}
	if in.RolloutStrategy != "" && (strategy == "" || in.Decision != "approved") {
		return nil, api.Fail(422, "invalid_review", "仅批准生产发布时可确认发布策略")
	}
	if in.Decision == "approved" {
		if strategy != "" && !in.RolloutStrategy.Matches(strategy) {
			return nil, api.Fail(409, "strategy_mismatch", "请刷新审批页并核对生产发布策略")
		}
		if err := delivery.RequireCurrent(r.Context(), tx, project, id); err != nil {
			return nil, err
		}
		if unbound {
			return nil, api.Fail(409, "invalid_release", "历史申请未绑定生产镜像，请驳回并重新申请")
		}
		if permit != nil {
			if err := delivery.RequirePermit(r.Context(), tx, project, *permit); err != nil {
				return nil, err
			}
		} else if _, err := quality.RequirePassed(r.Context(), tx, project, *run, digest); err != nil {
			return nil, err
		}
	}
	item, err := decisionResult(tx.QueryRow(r.Context(), `UPDATE release_plan SET status=$3,reviewed_by=$4,reviewed_at=clock_timestamp(),review_note=$5,
    confirmed_strategy=NULLIF($6,'')
 WHERE project_id=$1 AND id=$2 AND status='pending' RETURNING `+fields, project, id, in.Decision, a.ID, in.Note, in.RolloutStrategy))
	// A STABLE function in RETURNING sees the snapshot before this vote.
	if err == nil && item.BatchID != nil && item.Status == "approved" {
		err = tx.QueryRow(r.Context(), "SELECT batch_open($1,$2,$3)", project, *item.BatchID, *item.Wave).Scan(item.WaveReady)
	}
	return item, err
}

// Production promotions use the reviewed OCI digest, never a downloaded ZIP.
func download(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "release.download"); err != nil {
		return nil, err
	}
	project := r.PathValue("id")
	release := r.PathValue("release_id")
	var run int64
	var digest string
	var needsAdmission bool
	err := tx.QueryRow(r.Context(), `SELECT run_id,artifact_digest,
		require_release_publisher(project_id,id,$3),
		deployment_instant(deploy_from,deploy_until) IS NOT NULL OR publishers<>'[]' OR batch_id IS NOT NULL,
		CASE WHEN cd_id IS NULL THEN require_default_target(project_id,target) END FROM release_plan
		WHERE project_id=$1 AND id=$2 AND status='approved' AND target='staging' FOR SHARE`,
		project, release, a.ID).Scan(&run, &digest, nil, &needsAdmission, nil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "未找到已批准的预发布制品")
	}
	if err != nil {
		return nil, delivery.AdmissionError(err)
	}
	if _, err := quality.RequirePassed(r.Context(), tx, project, run, digest); err != nil {
		return nil, err
	}
	if err := delivery.RequireCurrent(r.Context(), tx, project, release); err != nil {
		return nil, err
	}
	if err := delivery.RequireBatch(r.Context(), tx, project, release, a.ID); err != nil {
		return nil, err
	}
	var data api.Zip
	err = tx.QueryRow(r.Context(), "SELECT artifact FROM build_run WHERE project_id=$1 AND id=$2", project, run).Scan(&data)
	if err != nil || !needsAdmission {
		return data, err
	}
	if r.Method == http.MethodGet {
		_, err = tx.Exec(r.Context(), `INSERT INTO staging_admission(project_id,release_id,principal_id)
			VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, project, release, a.ID)
		if err != nil {
			return nil, delivery.AdmissionError(err)
		}
	}
	// A HEAD or repeated GET still requires a live window after lock waits.
	return data, delivery.RequireWindow(r.Context(), tx, project, release)
}
