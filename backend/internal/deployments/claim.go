package deployments

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"devops/internal/api"
	"devops/internal/quality"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
)

type reservation struct {
	Operation       string                     `json:"operation_id"`
	Fingerprint     string                     `json:"target_fingerprint"`
	RolloutStrategy delivery.RequestedStrategy `json:"rollout_strategy"`
}

var operationID = regexp.MustCompile("^[a-f0-9]{32}$")
var targetFingerprint = regexp.MustCompile("^[a-f0-9]{64}$")

func conflict() error {
	return api.Fail(409, "deployment_claim_conflict", "生产计划已被占用、已执行或与操作记录不符")
}

// Both admission and receipts lock the same plan. Check prior receipts in a
// separate READ COMMITTED statement after waiting for concurrent writers.
type approval struct {
	run, permit *int64
	digest      string
	legacy      bool
	strategy    string
}

func lockApproval(r *http.Request, tx pgx.Tx, release, target, image string) (approval, error) {
	var a approval
	err := tx.QueryRow(r.Context(), `SELECT p.run_id,p.artifact_digest,p.permit_id,p.legacy_production,coalesce(p.rollout_strategy,'')
        FROM release_plan p LEFT JOIN build_run b ON b.project_id=p.project_id AND b.id=p.run_id
        WHERE p.project_id=$1 AND p.id=$2 AND p.status='approved'
            AND (p.permit_id IS NOT NULL OR (b.status='succeeded' AND b.artifact_digest=p.artifact_digest))
            AND ((p.target='staging' AND (($3='devops' AND b.template_ref='local-stack@1')
                OR ($3='site' AND b.template_ref='local-site@1')))
                OR (p.target='production' AND $3='production' AND p.image=$4))
        FOR UPDATE OF p`, r.PathValue("id"), release, target, image).Scan(&a.run, &a.digest, &a.permit, &a.legacy, &a.strategy)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, api.Fail(404, "not_found", "未找到与部署目标匹配的已批准制品")
	}
	return a, err
}

func (a approval) eligible(r *http.Request, tx pgx.Tx, release string) error {
	ctx, project := r.Context(), r.PathValue("id")
	if err := delivery.RequireCurrent(ctx, tx, project, release); err != nil {
		return err
	}
	if a.permit != nil {
		return delivery.RequirePermit(ctx, tx, project, *a.permit)
	}
	_, err := quality.RequirePassed(ctx, tx, project, *a.run, a.digest)
	return err
}

func claim(r *http.Request, tx pgx.Tx, actor api.Actor) (any, error) {
	if err := api.Require(r, tx, actor, "deployments.report"); err != nil {
		return nil, err
	}
	var in struct {
		reservation
		Image    string `json:"image"`
		Recovery bool   `json:"recovery_only"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if !operationID.MatchString(in.Operation) || !targetFingerprint.MatchString(in.Fingerprint) || in.Image == "" || len(in.Image) > 512 || strings.ContainsRune(in.Image, 0) {
		return nil, api.Fail(422, "invalid_input", "请检查生产操作标识、目标指纹和镜像")
	}
	ctx, project, id := r.Context(), r.PathValue("id"), r.PathValue("release_id")
	a, err := lockApproval(r, tx, id, "production", in.Image)
	if err != nil {
		return nil, err
	}
	if err := delivery.RequirePublisher(ctx, tx, project, id, actor.ID); err != nil {
		return nil, err
	}
	if !in.RolloutStrategy.Matches(a.strategy) || in.Recovery && !a.legacy {
		return nil, conflict()
	}
	var reported bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM deployment_record WHERE project_id=$1 AND release_id=$2 AND target='production')`, project, id).Scan(&reported); err != nil {
		return nil, err
	}
	if reported {
		return nil, conflict()
	}
	if !in.Recovery {
		if err = a.eligible(r, tx, id); err != nil {
			return nil, err
		}
	}
	// The claim_batch trigger checks every attempt, including an ON CONFLICT
	// replay, and pins the previous waves' evidence on the first reservation.
	tag, err := tx.Exec(ctx, `INSERT INTO production_claim(project_id,release_id,operation_id,target_fingerprint,created_by,recovery_only,rollout_strategy)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, project, id, in.Operation, in.Fingerprint, actor.ID, in.Recovery, a.strategy)
	if err != nil {
		return nil, delivery.AdmissionError(err)
	}
	if tag.RowsAffected() == 0 {
		var same bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM production_claim WHERE project_id=$1 AND release_id=$2 AND operation_id=$3 AND target_fingerprint=$4 AND created_by=$5 AND (NOT recovery_only OR $6) AND rollout_strategy=$7)`, project, id, in.Operation, in.Fingerprint, actor.ID, in.Recovery, a.strategy).Scan(&same); err != nil {
			return nil, err
		}
		if !same {
			return nil, conflict()
		}
		// ON CONFLICT may wait after the BEFORE trigger. A matching replay
		// still authorizes a new start, even with the same idempotency key.
		if !in.Recovery {
			if err := delivery.RequireWindow(ctx, tx, project, id); err != nil {
				return nil, err
			}
		}
	}
	in.RolloutStrategy = delivery.RequestedStrategy(a.strategy)
	return in.reservation, nil
}

func (a approval) authorizeReport(r *http.Request, tx pgx.Tx, actor api.Actor, in input, key string) error {
	ctx, project := r.Context(), r.PathValue("id")
	op, ok := strings.CutSuffix(key, "-"+in.Action+"-"+in.Status)
	if !ok || !operationID.MatchString(op) {
		return conflict()
	}
	var owner, recovery, restored bool
	err := tx.QueryRow(ctx, `SELECT created_by=$3 AND operation_id=$4,recovery_only,
    EXISTS(SELECT FROM deployment_record WHERE project_id=$1 AND release_id=$2 AND action='rollback')
    FROM production_claim WHERE project_id=$1 AND release_id=$2`, project, in.Release, actor.ID, op).Scan(&owner, &recovery, &restored)
	if errors.Is(err, pgx.ErrNoRows) {
		// Pre-upgrade drivers already recorded the random operation ID on deployment.
		if !a.legacy || in.Action != "rollback" {
			return conflict()
		}
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM deployment_record WHERE project_id=$1 AND release_id=$2 AND target='production'
      AND action='deploy' AND created_by=$3 AND operation_key=$4||'-deploy-'||status)`, project, in.Release, actor.ID, op).Scan(&owner)
	}
	if err != nil {
		return err
	}
	if !owner || restored || recovery && in.Action == "deploy" && in.Status == "succeeded" {
		return conflict()
	}
	return nil
}
