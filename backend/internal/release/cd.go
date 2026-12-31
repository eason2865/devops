package release

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type cdDestination struct {
	delivery.Destination
	environmentPolicy
}

type cdPipeline struct {
	Destinations       []cdDestination `json:"destinations"`
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Version            string          `json:"version"`
	Enabled            bool            `json:"enabled"`
	EnvironmentID      string          `json:"environment_id"`
	EnvironmentName    string          `json:"environment_name"`
	EnvironmentVersion string          `json:"environment_version"`
	Target             string          `json:"target"`
	RolloutStrategy    string          `json:"rollout_strategy,omitempty"`
	Helm               *delivery.Helm  `json:"helm,omitempty"`
	DeliveryMode       string          `json:"delivery_mode"`
	Ready              bool            `json:"ready"`
}

// Promotion compares the deployment path with prior releases. Keep mutable
// display names out of that comparison and snapshot only the chosen policy.
func (line cdPipeline) path() []delivery.Destination {
	path := make([]delivery.Destination, len(line.Destinations))
	for i, d := range line.Destinations {
		path[i] = d.Destination
	}
	return path
}

type cdEntry struct {
	cdPipeline
	CanEdit           bool `json:"can_edit"`
	EditRestricted    bool `json:"edit_restricted"`
	CanRequest        bool `json:"can_request"`
	RequestRestricted bool `json:"request_restricted"`
}

const cdColumns = `SELECT (
      SELECT jsonb_agg(jsonb_build_object('id',d.id::text,'name',d.name,'version',d.version::text,'target',d.target,
            'approval_mode',d.approval_mode,'approvers',environment_approvers(d.approver_ids),
            'approval_levels',d.approval_levels,'publishers',environment_approvers(d.publisher_ids))
            ORDER BY s.pos)
      FROM unnest(array_append(c.prerequisite_ids,c.environment_id)) WITH ORDINALITY s(id,pos)
      JOIN project_environment d ON d.project_id=c.project_id AND d.id=s.id
    ),c.id::text,c.name,c.version::text,c.enabled,
    c.environment_id::text,e.name,e.version::text,e.target,coalesce(c.rollout_strategy,''),c.helm,policy.delivery_mode,
    policy.delivery_mode<>'unsupported' AND c.enabled AND res.enabled AND e.enabled AND NOT EXISTS (
        SELECT 1 FROM unnest(c.prerequisite_ids) AS s(id)
        LEFT JOIN project_environment d ON d.project_id=c.project_id AND d.id=s.id
        LEFT JOIN project_resource r ON r.project_id=d.project_id AND r.id=d.resource_id
        WHERE d.enabled IS NOT TRUE OR r.enabled IS NOT TRUE OR d.target <> 'staging')`

const cdFrom = `
    FROM cd_pipeline c JOIN project_environment e ON e.project_id=c.project_id AND e.id=c.environment_id
    JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
    CROSS JOIN LATERAL (` + delivery.PathModeSQL + `) policy
    WHERE c.project_id=$1`

const cdFields = cdColumns + cdFrom

// Read actor-specific flags in the same snapshot as the directory. These
// flags never enter release snapshots or idempotent write responses.
const cdDirectory = cdColumns + `,
    $3::boolean AND cd_edit_allowed(c.project_id,c.id,$2),
    EXISTS (SELECT FROM cd_edit_policy p WHERE p.project_id=c.project_id AND p.cd_id=c.id AND cardinality(p.member_ids)>0),
    $4::boolean AND cd_request_allowed(c.project_id,c.id,$2),
    EXISTS (SELECT FROM cd_request_policy p WHERE p.project_id=c.project_id AND p.cd_id=c.id AND cardinality(p.member_ids)>0)
    ` + cdFrom + " ORDER BY c.id"

func positiveID(s string) bool {
	id, e := strconv.ParseInt(s, 10, 64)
	return e == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

func cdList(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	grants, err := api.ProjectGrants(r.Context(), tx, project, actor.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return nil, err
	}
	if !slices.Contains(grants, "release.view") && !slices.Contains(grants, "release.create") && !slices.Contains(grants, "deployments.view") {
		return nil, api.Fail(403, "forbidden", "操作权限已变更")
	}
	canEdit := slices.Contains(grants, "pipeline.edit") && slices.Contains(grants, "release.view")
	canRequest := slices.Contains(grants, "release.create") && slices.Contains(grants, "release.view")
	rows, err := tx.Query(r.Context(), cdDirectory, project, actor.ID, canEdit, canRequest)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cdEntry])
	if err != nil {
		return nil, err
	}
	// An environment can protect a channel before its first CD is created.
	var protected []string
	err = tx.QueryRow(r.Context(), `SELECT ARRAY(
	    SELECT lane FROM unnest(ARRAY['staging','production']) lane
	    WHERE NOT default_target_open($1,lane))`, project).Scan(&protected)
	return map[string]any{"items": items, "next_cursor": "", "protected_targets": protected}, err
}

func cdSave(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.CDWriteAccess(r, tx, actor); err != nil {
		return nil, err
	}
	var in struct {
		Name            string                     `json:"name"`
		Environment     string                     `json:"environment_id"`
		Prerequisites   []string                   `json:"prerequisite_ids"`
		RolloutStrategy delivery.RequestedStrategy `json:"rollout_strategy"`
		Helm            requestedHelm              `json:"helm"`
		Enabled         *bool                      `json:"enabled"`
		Version         string                     `json:"version"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	create := r.Method == http.MethodPost
	if in.Name == "" || strings.EqualFold(in.Name, "Default") || utf8.RuneCountInString(in.Name) > 64 ||
		strings.IndexFunc(in.Name, unicode.IsControl) >= 0 || in.Enabled == nil || !positiveID(in.Environment) ||
		create && in.Version != "" || !create && !positiveID(in.Version) {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	project, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ctx := r.Context()
	// Inventory edits lock the same project first. Keep a consistent order
	// when checking resources and the per-project CD limit.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", project); err != nil {
		return nil, err
	}
	// Legacy edits (including enable/disable) keep the path and rollout
	// configuration from the exact revision the caller is editing.
	prior := []int64{}
	var previousStrategy string
	var previousHelm *delivery.Helm
	if !create {
		err := tx.QueryRow(ctx, `SELECT prerequisite_ids,coalesce(rollout_strategy,''),helm FROM cd_pipeline
            WHERE project_id=$1 AND id=$2 AND version=$3 FOR UPDATE`, project, r.PathValue("cd_id"), in.Version).
			Scan(&prior, &previousStrategy, &previousHelm)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, delivery.Changed()
		}
		if err != nil {
			return nil, err
		}
	}
	if in.Prerequisites != nil {
		prior = []int64{}
		seen := map[string]bool{in.Environment: true}
		for _, id := range in.Prerequisites {
			if !positiveID(id) || seen[id] || len(prior) >= 99 {
				return nil, api.Fail(422, "invalid_path", "请按顺序选择不重复的发布环境")
			}
			seen[id] = true
			value, _ := strconv.ParseInt(id, 10, 64)
			prior = append(prior, value)
		}
	}
	var count int
	var mode string
	var production bool
	err := tx.QueryRow(ctx, `WITH c AS (SELECT $1::bigint AS project_id,$2::bigint AS environment_id,$3::bigint[] AS prerequisite_ids)
 SELECT count(*),(SELECT delivery_mode FROM c CROSS JOIN LATERAL (`+delivery.PathModeSQL+`) policy),
    count(*) FILTER (WHERE e.id=$2 AND e.target='production')>0 FROM project_environment e
 JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
 WHERE e.project_id=$1 AND (e.id=$2 OR (e.id=ANY($3::bigint[]) AND e.target='staging'))
 AND (NOT $4 OR (e.enabled AND res.enabled))`, project, in.Environment, prior, *in.Enabled).Scan(&count, &mode, &production)
	if err != nil {
		return nil, err
	}
	if count != len(prior)+1 {
		return nil, delivery.Changed()
	}
	if !production && (in.RolloutStrategy != "" || in.Helm.config != nil) {
		return nil, api.Fail(422, "invalid_input", "仅生产环境可设置发布策略")
	}
	if mode == "unsupported" {
		// Allow disabling an old path so its environments can be retired.
		var retiring bool
		if !create && !*in.Enabled && in.Helm.config == nil {
			err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cd_pipeline WHERE project_id=$1 AND id=$2
				AND environment_id=$3 AND prerequisite_ids=$4 AND enabled
				AND ($5='' OR rollout_strategy=$5))`, project, r.PathValue("cd_id"), in.Environment, prior, in.RolloutStrategy).Scan(&retiring)
			if err != nil {
				return nil, err
			}
		}
		if !retiring {
			return nil, unsupportedDeployment()
		}
	}
	if production && in.RolloutStrategy == "" {
		in.RolloutStrategy = delivery.RequestedStrategy(previousStrategy)
	}
	helm := in.Helm.config
	if in.RolloutStrategy == "helm" && helm == nil {
		helm = previousHelm
	}
	if (in.RolloutStrategy == "helm") != (helm != nil) {
		return nil, api.Fail(422, "invalid_input", "仅 Helm 发布需要填写完整的 Chart 和 Values 配置")
	}
	var id int64
	if create {
		err = tx.QueryRow(ctx, `INSERT INTO cd_pipeline(project_id,name,environment_id,enabled,prerequisite_ids,rollout_strategy,helm)
            SELECT $1,$2,$3,$4,$5,NULLIF($6,''),$7 WHERE (SELECT count(*) FROM cd_pipeline WHERE project_id=$1)<64
            RETURNING id`, project, in.Name, in.Environment, *in.Enabled, prior, in.RolloutStrategy, helm).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(409, "cd_limit", "每个项目最多 64 条发布流水线")
		}
	} else {
		err = tx.QueryRow(ctx, `UPDATE cd_pipeline SET name=$2,environment_id=$3,enabled=$4,prerequisite_ids=$7,
            rollout_strategy=NULLIF($8,''),helm=$9,
            version=version+1 WHERE project_id=$1 AND id=$5 AND version=$6
            RETURNING id`, project, in.Name, in.Environment, *in.Enabled, r.PathValue("cd_id"), in.Version, prior, in.RolloutStrategy, helm).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, delivery.Changed()
		}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return nil, api.Fail(409, "cd_name_taken", "发布流水线名称已存在")
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, cdFields+" AND c.id=$2", project, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectOneRow(rows, pgx.RowToStructByPos[cdPipeline])
}

func unsupportedDeployment() error {
	return api.Fail(422, "unsupported_deployment", "生产通道仅支持 Kubernetes。非生产阶段须使用同一类型的构建制品。")
}

// The artifact gate independently validates the build in this project.
// Only the CD and environment determine the deployment destination.
func resolveCD(r *http.Request, tx pgx.Tx, target, cd, version, environment, environmentVersion string, run *int64) (delivery.Snapshot, error) {
	var s delivery.Snapshot
	project := r.PathValue("id")
	if cd == "" || cd == "default" {
		if environment != "" || version != "" && version != "0" || environmentVersion != "" && environmentVersion != "0" {
			return s, delivery.Changed()
		}
		s = delivery.Snapshot{CDID: "default", CDName: "Default", CDVersion: "0", EnvironmentVersion: "0"}
		if target == "production" {
			s.RolloutStrategy = "canary"
		}
		return s, nil
	}
	if !positiveID(cd) || !positiveID(version) || !positiveID(environmentVersion) {
		return s, api.Fail(422, "invalid_release", "请检查构建、目标环境和发布理由")
	}
	ctx := r.Context()
	rows, err := tx.Query(ctx, cdFields+" AND c.id=$2 AND c.version=$3 FOR SHARE OF c,e,res", project, cd, version)
	if err != nil {
		return s, err
	}
	line, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[cdPipeline])
	if errors.Is(err, pgx.ErrNoRows) {
		return s, delivery.Changed()
	}
	if err != nil {
		return s, err
	}
	if line.DeliveryMode == "unsupported" {
		return s, unsupportedDeployment()
	}
	if !line.Ready || (run == nil && len(line.Destinations) > 1) {
		return s, delivery.Changed()
	}
	if line.DeliveryMode != "image" {
		var compatible bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM build_run WHERE project_id=$1 AND id=$2 AND template_ref=$3)`,
			project, run, "local-"+line.DeliveryMode+"@1").Scan(&compatible)
		if err != nil {
			return s, err
		}
		if !compatible {
			return s, api.Fail(422, "unsupported_deployment", "构建制品与发布路径不兼容，请选择匹配的构建")
		}
	}
	if environment == "" {
		environment = line.EnvironmentID
	}
	path := line.path()
	for index, d := range path {
		if d.ID != environment || d.Version != environmentVersion || d.Target != target {
			continue
		}
		if index > 0 {
			var ready bool
			err = tx.QueryRow(ctx, `SELECT cd_can_promote($1,$2,$3,$4,$5,$6)`, project, cd, version, run, environment, path).Scan(&ready)
			if err != nil {
				return s, err
			}
			if !ready {
				return s, api.Fail(409, "promotion_required", "请先在前序环境按顺序成功部署同一构建")
			}
		}
		s = delivery.Snapshot{CDID: line.ID, CDName: line.Name, CDVersion: line.Version, EnvironmentID: d.ID, EnvironmentName: d.Name, EnvironmentVersion: d.Version, Path: path}
		if d.Target == "production" {
			s.RolloutStrategy = line.RolloutStrategy
			s.Helm = line.Helm
		}
		return s, nil
	}
	return s, delivery.Changed()
}
