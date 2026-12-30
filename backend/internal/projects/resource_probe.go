package projects

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type resourceListRow struct {
	inventoryRow
	Probe json.RawMessage `json:"probe,omitempty"`
}

type probeTarget struct {
	ProjectID  string          `json:"project_id"`
	ID         string          `json:"id"`
	Version    string          `json:"version"`
	Kind       string          `json:"kind"`
	Address    string          `json:"address"`
	Server     string          `json:"api_server,omitempty"`
	CA         string          `json:"ca_sha256,omitempty"`
	Enabled    bool            `json:"enabled"`
	ServerTime time.Time       `json:"server_time"`
	Probe      json.RawMessage `json:"probe,omitempty"`
}

// The inventory query deliberately projects no per-node details. Use one
// statement timestamp for all rows, independent of the browser's clock.
const probeJoinSQL = `LEFT JOIN resource_probe p ON
 (p.project_id,p.resource_id,p.resource_version)=(r.project_id,r.id,r.version) AND r.enabled`
const probeSummarySQL = `CASE WHEN p.resource_id IS NOT NULL THEN jsonb_strip_nulls(jsonb_build_object(
 'status',CASE WHEN p.observed_at+interval '5 minutes'<=statement_timestamp() THEN 'stale' ELSE p.status END,
 'observed_at',to_char(p.observed_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'expires_at',to_char((p.observed_at+interval '5 minutes') AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'server_time',to_char(statement_timestamp() AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
 'reporter_id',p.reporter_id::text,'error',p.error,'node_count',p.node_count,'ready_count',p.ready_count))
 END`

func resourceProbe(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if api.IsExternal(r) || r.Method == "POST" {
		if err := api.Require(r, tx, a, "project.manage"); err != nil {
			return nil, err
		}
	} else {
		show, err := inventoryAccess(r, tx, a)
		if err != nil {
			return nil, err
		}
		if !show {
			return nil, api.Fail(403, "forbidden", "当前账号没有查看探测结果的权限。")
		}
	}
	ctx, project, id := r.Context(), r.PathValue("id"), r.PathValue("resource_id")
	missing := api.Fail(404, "not_found", "资源不存在或不可见")
	if r.Method == "GET" || r.Method == "HEAD" {
		t := probeTarget{ProjectID: project, ID: id}
		err := tx.QueryRow(ctx, `SELECT r.version::text,r.kind,r.address,r.api_server,r.ca_sha256,r.enabled,statement_timestamp(),
   `+probeSummarySQL+` || CASE WHEN p.details IS NULL THEN '{}'::jsonb ELSE jsonb_build_object(r.kind,p.details) END
   FROM project_resource r `+probeJoinSQL+` WHERE r.project_id=$1 AND r.id=$2`, project, id).
			Scan(&t.Version, &t.Kind, &t.Address, &t.Server, &t.CA, &t.Enabled, &t.ServerTime, &t.Probe)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, missing
		}
		t.ServerTime = t.ServerTime.UTC()
		return t, err
	}

	// Lock the registered identity before checking the version. The clock
	// window is evaluated after waiting for any simultaneous edit or report.
	var kind, version string
	var enabled bool
	err := tx.QueryRow(ctx, `SELECT kind,version::text,enabled FROM project_resource
   WHERE project_id=$1 AND id=$2 FOR UPDATE`, project, id).Scan(&kind, &version, &enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	report, valid := decodeProbe(r, kind)
	if !valid {
		return nil, api.Fail(422, "invalid_probe", "请检查资源探测字段与格式")
	}
	if !enabled || report.version != version {
		return nil, api.Fail(409, "resource_conflict", "资源已停用或版本已变更，请重新获取资源")
	}
	tag, err := tx.Exec(ctx, `INSERT INTO resource_probe
  (project_id,resource_id,resource_version,observed_at,reporter_id,status,error,node_count,ready_count,details)
  SELECT $1,$2,$3,$4,$5,$6,nullif($7,''),$8,$9,$10
  WHERE $4::timestamptz BETWEEN statement_timestamp()-interval '120 seconds' AND statement_timestamp()
  ON CONFLICT(project_id,resource_id) DO UPDATE SET
   resource_version=excluded.resource_version,observed_at=excluded.observed_at,reporter_id=excluded.reporter_id,
   status=excluded.status,error=excluded.error,node_count=excluded.node_count,
   ready_count=excluded.ready_count,details=excluded.details
  WHERE resource_probe.observed_at<excluded.observed_at`, project, id, version, report.observedAt, a.ID,
		report.status, report.failure, report.nodes, report.ready, report.details)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, api.Fail(409, "stale_probe", "探测时间超出范围或已有更新记录，请重新探测")
	}
	return map[string]string{"id": id}, nil
}
