package projects

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func registerInventory(m *http.ServeMux) {
	api.Handle(m, "GET /api/projects/{id}/resources/kubeconfig_key", deploymentKey)
	api.Handle(m, "GET /api/projects/{id}/releases/{release_id}/kubeconfig/download", releaseConfig)
	api.Handle(m, "GET /api/projects/{id}/resources", resources)
	api.Handle(m, "POST /api/projects/{id}/resources", resources)
	api.Handle(m, "PATCH /api/projects/{id}/resources/{resource_id}", resources)
	api.Handle(m, "GET /api/projects/{id}/resources/{resource_id}/probe", resourceProbe)
	api.Handle(m, "POST /api/projects/{id}/resources/{resource_id}/probe", resourceProbe)
	api.Handle(m, "GET /api/projects/{id}/approvers", approvers)
	api.Handle(m, "GET /api/projects/{id}/publishers", publishers)
	api.Handle(m, "GET /api/projects/{id}/environments", environments)
	api.Handle(m, "POST /api/projects/{id}/environments", environments)
	api.Handle(m, "PATCH /api/projects/{id}/environments/{environment_id}", environments)
}

type inventoryRow struct {
	Server       string `json:"api_server,omitempty"`
	CA           string `json:"ca_sha256,omitempty"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Address      string `json:"address"`
	Version      string `json:"version"`
	Enabled      bool   `json:"enabled"`
	ResourceID   string `json:"resource_id,omitempty"`
	ResourceName string `json:"resource_name,omitempty"`
	Target       string `json:"target,omitempty"`
	DeliveryMode string `json:"delivery_mode,omitempty"`
	Category     string `json:"category,omitempty"`
	Namespace    string `json:"namespace"`
}
type edit struct {
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled"`
	Version string `json:"version"`
}

var addressPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,252}$`)
var contextPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}$`)
var namespacePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (v edit) valid(id string) bool {
	return v.Enabled != nil && v.Name != "" && utf8.RuneCountInString(v.Name) <= 64 && strings.IndexFunc(v.Name, unicode.IsControl) < 0 &&
		((id == "" && v.Version == "") || (id != "" && positive(v.Version) > 0))
}

// Release viewers may choose a target but do not automatically gain access to telemetry.
func inventoryAccess(r *http.Request, tx pgx.Tx, a api.Actor) (showProbes bool, err error) {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false, api.Require(r, tx, a, "project.manage")
	}
	grants, err := api.ProjectGrants(r.Context(), tx, positive(r.PathValue("id")), a.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, api.Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return false, err
	}
	if slices.Contains(grants, "project.manage") || slices.Contains(grants, "deployments.view") {
		return true, nil
	}
	if slices.Contains(grants, "release.view") {
		return false, nil
	}
	return false, api.Fail(403, "forbidden", "当前账号没有操作权限。")
}
func inventoryResult(id string, err error) (any, error) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "approval_conflict" {
		return nil, api.Fail(409, "approval_conflict", "同一部署目标已有启用的环境，请先停用重复环境再设置发布或审批限制")
	}
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "23505" {
		return nil, api.Fail(409, "resource_conflict", "名称或地址重复、版本已变更或已达上限")
	}
	return map[string]string{"id": id}, err
}
func resources(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	showProbes, err := inventoryAccess(r, tx, a)
	if err != nil {
		return nil, err
	}
	ctx, project, id := r.Context(), r.PathValue("id"), r.PathValue("resource_id")
	if r.Method == "GET" || r.Method == "HEAD" {
		rows, err := tx.Query(ctx, `SELECT r.id::text,r.name,r.kind,r.address,r.version::text,r.enabled,
 r.api_server AS server,r.ca_sha256 AS ca,`+probeSummarySQL+` AS probe
 FROM project_resource r `+probeJoinSQL+` AND $2
 WHERE r.project_id=$1 ORDER BY r.id DESC`, project, showProbes)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[resourceListRow])
		return api.Page(list, ""), err
	}
	var in struct {
		edit
		Kind    string `json:"kind"`
		Address string `json:"address"`
		Sealed  string `json:"sealed_config"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if !in.valid(id) || !(in.Kind == "kubernetes" && contextPattern.MatchString(in.Address) || in.Kind == "vm" && addressPattern.MatchString(in.Address)) {
		return nil, api.Fail(422, "invalid_resource", "请检查资源名称、集群上下文或主机地址")
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", positive(project)); err != nil {
		return nil, err
	}
	var out string
	var identity clusterIdentity
	if in.Sealed != "" {
		var valid bool
		identity, valid = validateConfig(in.Sealed, project, in.Address)
		if !valid || in.Kind != "kubernetes" {
			return nil, api.Fail(422, "invalid_kubeconfig", "请重新导入并加密集群配置")
		}
	}
	if id == "" {
		err := tx.QueryRow(ctx, `INSERT INTO project_resource(project_id,name,kind,address,enabled,sealed_config,api_server,ca_sha256) SELECT $1,$2,$3,$4,$5,nullif($6,''),$7,$8
 WHERE (SELECT count(*) FROM project_resource WHERE project_id=$1)<100 RETURNING id::text`, project, in.Name, in.Kind, in.Address, *in.Enabled, in.Sealed, identity.Server, identity.CA).Scan(&out)
		return inventoryResult(out, err)
	}
	var used bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM project_environment WHERE project_id=$1 AND resource_id=$2 AND enabled)", project, id).Scan(&used); err != nil {
		return nil, err
	}
	if used && !*in.Enabled {
		return nil, api.Fail(409, "resource_used", "请先停用引用此资源的环境")
	}
	err = tx.QueryRow(ctx, `UPDATE project_resource SET name=$3,enabled=$4,version=version+1,
 sealed_config=coalesce(nullif($8,''),sealed_config),api_server=coalesce(nullif($9,''),api_server),ca_sha256=coalesce(nullif($10,''),ca_sha256)
 WHERE project_id=$1 AND id=$2 AND version=$5 AND kind=$6 AND address=$7
 AND ($8='' OR (api_server=$9 AND ca_sha256=$10) OR (sealed_config IS NULL AND NOT $11))
 RETURNING id::text`, project, id, in.Name, *in.Enabled, in.Version, in.Kind, in.Address, in.Sealed, identity.Server, identity.CA, used).Scan(&out)
	return inventoryResult(out, err)
}

// A category is a display label. Only the immutable target selects the
// deployment channel, including for custom categories.
func environmentCategory(value *string, target string) (string, bool) {
	if value == nil {
		return target, true
	}
	category := strings.TrimSpace(*value)
	if category == "" || utf8.RuneCountInString(category) > 32 ||
		strings.IndexFunc(category, unicode.IsControl) >= 0 || strings.ContainsAny(category, "\u2028\u2029") {
		return "", false
	}
	switch strings.ToLower(category) {
	case "production", "prod", "生产", "生产环境":
		return "production", target == "production"
	case "development", "开发":
		return "development", target == "staging"
	case "test", "测试":
		return "test", target == "staging"
	case "integration", "集成":
		return "integration", target == "staging"
	case "uat", "验收":
		return "uat", target == "staging"
	case "staging", "预发布":
		return "staging", target == "staging"
	}
	return category, true
}

func environments(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if _, err := inventoryAccess(r, tx, a); err != nil {
		return nil, err
	}
	ctx, project, id := r.Context(), r.PathValue("id"), r.PathValue("environment_id")
	if r.Method == "GET" || r.Method == "HEAD" {
		rows, err := tx.Query(ctx, `SELECT e.id::text,e.name,res.kind,res.address,e.version::text,e.enabled,e.resource_id::text AS resourceid,
 res.name AS resourcename,res.api_server AS server,res.ca_sha256 AS ca,e.target,coalesce(nullif(e.category,''),e.target) AS category,e.namespace,
 `+delivery.EnvironmentModeSQL+` AS deliverymode,e.approval_mode AS approvalmode,environment_approvers(e.approver_ids) AS approvers,
 e.approval_levels AS approvallevels,environment_approvers(e.publisher_ids) AS publishers
 FROM project_environment e JOIN project_resource res ON res.id=e.resource_id AND res.project_id=e.project_id WHERE e.project_id=$1 ORDER BY e.id DESC`, project)
		if err != nil {
			return nil, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByName[environmentRow])
		return api.Page(list, ""), err
	}
	var in struct {
		edit
		approvalInput
		publisherInput
		Resource  string  `json:"resource_id"`
		Target    string  `json:"target"`
		Category  *string `json:"category"`
		Namespace string  `json:"namespace"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	invalid := api.Fail(422, "invalid_environment", "请检查环境名称、类型、资源或命名空间")
	if !in.valid(id) || positive(in.Resource) == 0 || (in.Target != "staging" && in.Target != "production") {
		return nil, invalid
	}
	category, valid := environmentCategory(in.Category, in.Target)
	if !valid {
		return nil, invalid
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", positive(project)); err != nil {
		return nil, err
	}
	var kind string
	err := tx.QueryRow(ctx, "SELECT kind FROM project_resource WHERE project_id=$1 AND id=$2 AND (enabled OR NOT $3) FOR SHARE", project, in.Resource, *in.Enabled).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, invalid
	}
	if err != nil {
		return nil, err
	}
	if (kind == "kubernetes" && !namespacePattern.MatchString(in.Namespace)) || (kind == "vm" && in.Namespace != "") {
		return nil, invalid
	}
	if kind == "vm" && in.Target == "production" && (id == "" || *in.Enabled) {
		return nil, api.Fail(422, "unsupported_deployment", "生产通道仅支持 Kubernetes。VM 可用于非生产站点发布。")
	}
	policy, err := in.approvalInput.resolve(ctx, tx, positive(project))
	if err != nil {
		return nil, err
	}
	ids, err := in.publisherInput.ids()
	if err != nil {
		return nil, err
	}
	finish := func(row pgx.Row) (any, error) {
		var out string
		var savedIDs []int64
		err := row.Scan(&out, &savedIDs)
		if err == nil && len(savedIDs) > 0 && (*in.Enabled || ids != nil) {
			err = checkPublishers(ctx, tx, project, out, savedIDs)
		}
		return inventoryResult(out, err)
	}
	if id == "" {
		if policy.mode == "" {
			policy = environmentPolicy{mode: "project", ids: []int64{}, levels: []delivery.ApprovalLevel{}}
		}
		return finish(tx.QueryRow(ctx, `INSERT INTO project_environment(project_id,name,resource_id,target,namespace,enabled,category,approval_mode,approver_ids,approval_levels,publisher_ids)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,coalesce($11::bigint[],'{}')
 WHERE (SELECT count(*) FROM project_environment WHERE project_id=$1)<100 RETURNING id::text,publisher_ids`, project, in.Name, in.Resource, in.Target, in.Namespace, *in.Enabled, category, policy.mode, policy.ids, policy.levels, ids))
	}
	var active bool
	if err := tx.QueryRow(ctx, "SELECT enabled FROM project_environment WHERE project_id=$1 AND id=$2 FOR UPDATE", project, id).Scan(&active); err != nil {
		return inventoryResult("", err)
	}
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM cd_pipeline WHERE project_id=$1 AND enabled AND (environment_id=$2 OR $2::bigint=ANY(prerequisite_ids)))", project, id).Scan(&active); err != nil {
		return nil, err
	}
	if active {
		return nil, api.Fail(409, "environment_used", "请先停用引用此环境的 CD 流水线")
	}
	return finish(tx.QueryRow(ctx, `UPDATE project_environment SET name=$3,enabled=$4,version=version+1,category=$9,
 approval_mode=coalesce(nullif($10,''),approval_mode),approver_ids=coalesce($11,approver_ids),
 approval_levels=CASE WHEN $10='' THEN approval_levels ELSE $12::jsonb END,publisher_ids=coalesce($13,publisher_ids)
 WHERE project_id=$1 AND id=$2 AND version=$5 AND resource_id=$6 AND target=$7 AND namespace=$8 RETURNING id::text,publisher_ids`, project, id, in.Name, *in.Enabled, in.Version, in.Resource, in.Target, in.Namespace, category, policy.mode, policy.ids, policy.levels, ids))
}
