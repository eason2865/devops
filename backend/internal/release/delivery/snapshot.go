// Package delivery pins the approved destination across release and deployment.
package delivery

import (
	"context"
	"errors"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type Destination struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Target  string `json:"target"`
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
    'cd_path',cd_path,'cd_version',cd_version::text,'environment_id',coalesce(environment_id::text,''),
    'environment_name',coalesce(nullif(environment_name,''),target),'environment_version',environment_version::text)`

const CurrentSQL = `SELECT 1 FROM cd_pipeline c JOIN project_environment e ON e.project_id=c.project_id AND e.id=release_plan.environment_id
    JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
    WHERE c.project_id=release_plan.project_id AND c.id=release_plan.cd_id AND c.version=release_plan.cd_version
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
