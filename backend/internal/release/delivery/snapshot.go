// Package delivery pins the approved destination across release and deployment.
package delivery

import (
	"context"
	"encoding/json"
	"errors"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// RequestedStrategy distinguishes omitted legacy input from explicit null,
// empty or unknown values. Omission only authorizes a canary rollout.
type RequestedStrategy string

func (s *RequestedStrategy) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || (value != "canary" && value != "rolling" && value != "helm") {
		return errors.New("invalid rollout strategy")
	}
	*s = RequestedStrategy(value)
	return nil
}

func (s RequestedStrategy) Matches(strategy string) bool {
	if s == "" {
		return strategy == "canary"
	}
	return string(s) == strategy
}

// ApprovalLevel references the ordered, immutable reviewer directory on a release.
type ApprovalLevel struct {
	Mode        string   `json:"mode"`
	ApproverIDs []string `json:"approver_ids"`
}

type Destination struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Target  string `json:"target"`
}

// Helm pins metadata only. The operator keeps the chart archive and values.
type Helm struct {
	Release      string `json:"release"`
	Chart        string `json:"chart"`
	Version      string `json:"version"`
	ChartDigest  string `json:"chart_digest"`
	ValuesDigest string `json:"values_digest"`
	ImageKey     string `json:"image_key"`
}

type Snapshot struct {
	Path               []Destination `json:"cd_path,omitempty"`
	Source             string        `json:"source"`
	PermitID           string        `json:"permit_id,omitempty"`
	Evidence           string        `json:"permit_evidence,omitempty"`
	Expires            string        `json:"permit_expires_at,omitempty"`
	CDID               string        `json:"cd_id"`
	CDName             string        `json:"cd_name"`
	CDVersion          string        `json:"cd_version"`
	RolloutStrategy    string        `json:"rollout_strategy,omitempty"`
	Helm               *Helm         `json:"helm,omitempty"`
	EnvironmentID      string        `json:"environment_id"`
	EnvironmentName    string        `json:"environment_name"`
	EnvironmentVersion string        `json:"environment_version"`
}

const SnapshotSQL = `jsonb_build_object(
    'source',CASE WHEN permit_id IS NULL THEN 'build' ELSE 'external' END,
    'permit_id',permit_id::text,
    'permit_evidence',(SELECT i.evidence FROM external_image_permit i WHERE i.id=release_plan.permit_id),
    'permit_expires_at',(SELECT i.expires_at FROM external_image_permit i WHERE i.id=release_plan.permit_id),
    'cd_id',coalesce(cd_id::text,'default'),'cd_name',cd_name,
    'rollout_strategy',release_plan.rollout_strategy,'helm',release_plan.helm,
    'cd_path',cd_path,'cd_version',cd_version::text,'environment_id',coalesce(environment_id::text,''),
    'environment_name',coalesce(nullif(environment_name,''),target),'environment_version',environment_version::text)`

// EnvironmentModeSQL mirrors the public production and staging drivers. The
// operator still verifies live coordinates and credentials before deployment.
const EnvironmentModeSQL = `CASE
    WHEN e.target='production' AND res.kind='kubernetes' THEN 'image'
    WHEN e.target='staging' AND res.kind='kubernetes' AND res.address='docker-desktop' AND e.namespace='devops' THEN 'stack'
    WHEN e.target='staging' AND res.kind IN ('kubernetes','vm') THEN 'site'
    ELSE 'unsupported' END`

// All stages promote the same build. A production image may originate from
// either build type, but stack and site require mutually exclusive archives.
const PathModeSQL = `SELECT CASE
    WHEN bool_or(mode='unsupported') OR (bool_or(mode='site') AND bool_or(mode='stack')) THEN 'unsupported'
    WHEN bool_or(mode='stack') THEN 'stack'
    WHEN bool_or(mode='site') THEN 'site'
    ELSE 'image' END AS delivery_mode
    FROM (SELECT ` + EnvironmentModeSQL + ` AS mode
      FROM unnest(array_append(c.prerequisite_ids,c.environment_id)) AS step(id)
      LEFT JOIN project_environment e ON e.project_id=c.project_id AND e.id=step.id
      LEFT JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id) path`

const CurrentSQL = `SELECT 1 FROM cd_pipeline c JOIN project_environment e ON e.project_id=c.project_id AND e.id=release_plan.environment_id
    JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
    CROSS JOIN LATERAL (` + PathModeSQL + `) policy
    WHERE c.project_id=release_plan.project_id AND c.id=release_plan.cd_id AND c.version=release_plan.cd_version
      AND (release_plan.target<>'production' OR (c.rollout_strategy=release_plan.rollout_strategy
        AND c.helm IS NOT DISTINCT FROM release_plan.helm))
      AND (policy.delivery_mode='image' OR (policy.delivery_mode IN ('site','stack') AND EXISTS(
        SELECT 1 FROM build_run b WHERE b.project_id=release_plan.project_id AND b.id=release_plan.run_id
          AND b.template_ref='local-'||policy.delivery_mode||'@1')))
      AND c.enabled AND res.enabled AND e.enabled AND e.id=release_plan.environment_id AND e.target=release_plan.target
      AND e.version=release_plan.environment_version
      AND (c.environment_id=e.id OR e.id=ANY(c.prerequisite_ids))
      AND cd_can_promote(c.project_id,c.id,c.version,release_plan.run_id,e.id,release_plan.cd_path)`

// Shared locks make a change to either resource wait for this operation.
// A previous approval cannot be reused with a newly edited destination.
func RequireCurrent(ctx context.Context, tx pgx.Tx, project, id string) error {
	var valid bool
	err := tx.QueryRow(ctx, `SELECT cd_id IS NULL OR EXISTS(`+CurrentSQL+` FOR SHARE OF c,e,res)
        FROM release_plan WHERE project_id=$1 AND id=$2`, project, id).Scan(&valid)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !valid {
		return Changed()
	}
	return err
}

func Changed() error {
	return api.Fail(409, "delivery_changed", "发布流水线或环境已变更，请重新申请")
}

// RequirePublisher checks the frozen directory against live project access.
// Callers must still check the action's baseline project permission.
func RequirePublisher(ctx context.Context, tx pgx.Tx, project, release string, actor int64) error {
	err := tx.QueryRow(ctx, `SELECT require_release_publisher(project_id,id,$3)
		FROM release_plan WHERE project_id=$1 AND id=$2`, project, release, actor).Scan(nil)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.Fail(404, "not_found", "未找到发布申请")
	}
	return AdmissionError(err)
}

func RequireWindow(ctx context.Context, tx pgx.Tx, project, id string) error {
	err := tx.QueryRow(ctx, `SELECT deployment_instant(deploy_from,deploy_until)
		FROM release_plan WHERE project_id=$1 AND id=$2`, project, id).Scan(nil)
	return AdmissionError(err)
}

// RequireBatch is an admission check only. An operation that has already
// started must still be able to report what happened and restore service.
func RequireBatch(ctx context.Context, tx pgx.Tx, project, release string, actor int64) error {
	err := tx.QueryRow(ctx, `SELECT require_batch(project_id,id,$3)
		FROM release_plan WHERE project_id=$1 AND id=$2`, project, release, actor).Scan(nil)
	if errors.Is(err, pgx.ErrNoRows) {
		return api.Fail(404, "not_found", "未找到发布申请")
	}
	return AdmissionError(err)
}

// LockReceipt serializes reports for the same destination before PostgreSQL
// allocates the receipt ID. A BEFORE INSERT trigger alone runs too late.
func LockReceipt(ctx context.Context, tx pgx.Tx, project, release string) error {
	_, err := tx.Exec(ctx, `SELECT lock_receipt_environment(environment_id)
		FROM release_plan WHERE project_id=$1 AND id=$2`, project, release)
	return AdmissionError(err)
}

func AdmissionError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.Code == "55P03" {
			return api.Fail(409, "release_busy", "发布申请正在变更，请刷新后重试")
		}
		switch pg.ConstraintName {
		case "batch_blocked":
			return api.Fail(409, "batch_blocked", "请先完成发布计划审批和前序批次部署")
		case "batch_stale":
			return api.Fail(409, "batch_stale", "前序批次已重新部署，请重新申请发布")
		case "protected_target":
			return api.Fail(409, "protected_target", "此发布通道已有受限环境，请选择命名的 CD 流水线")
		case "not_publisher":
			return api.Fail(403, "not_publisher", "你不是该环境当前有权限的发布人")
		case "publishers_unavailable":
			return api.Fail(409, "publishers_unavailable", "环境发布人不可用，请检查名单及项目权限")
		case "deployment_window_not_open":
			return api.Fail(409, "deployment_window_not_open", "部署窗口尚未开启")
		case "deployment_window_closed":
			return api.Fail(409, "deployment_window_closed", "部署窗口已结束，请重新申请发布")
		case "admission_required":
			return api.Fail(409, "admission_required", "请使用已领取本次预发布制品的账号上报")
		}
	}
	return err
}
