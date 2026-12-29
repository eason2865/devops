package build

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"devops/internal/api"
	"devops/internal/quality"
	"github.com/jackc/pgx/v5"
)

type imageReceipt struct {
	Image     string    `json:"image"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

var imageRef = regexp.MustCompile(`^([a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*)(?::([1-9][0-9]{0,4}))?(/[a-z0-9]+(?:[._-][a-z0-9]+)*)+@sha256:[a-f0-9]{64}$`)

func validImage(ref string) bool {
	if len(ref) > 512 {
		return false
	}
	parts := imageRef.FindStringSubmatch(ref)
	if parts == nil {
		return false
	}
	if parts[2] != "" {
		n, _ := strconv.Atoi(parts[2])
		return n <= 65535
	}
	return parts[1] == "localhost" || strings.Contains(parts[1], ".")
}

func listImages(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "pipeline.view"); err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT image,created_by::text,created_at FROM run_image
 WHERE project_id=$1 AND run_id=$2 ORDER BY created_at DESC,image`, r.PathValue("id"), r.PathValue("run_id"))
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[imageReceipt])
	return api.Page(items, ""), err
}

// This records a publisher's attestation. Do not follow a user-supplied URL
// from the API. Deployment independently enforces the target repository.
func registerImage(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "deployments.report"); err != nil {
		return nil, err
	}
	var in struct {
		Image  string `json:"image"`
		Digest string `json:"artifact_digest"`
	}
	if err := api.Decode(r, &in); err != nil {
		return nil, err
	}
	if !validImage(in.Image) || in.Digest == "" {
		return nil, api.Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	id := r.PathValue("id")
	run, _ := strconv.ParseInt(r.PathValue("run_id"), 10, 64)
	ctx := r.Context()
	if _, err := quality.RequirePassed(ctx, tx, id, run, in.Digest); err != nil {
		return nil, err
	}
	// Serialize the per-build cap across replicas.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", -run); err != nil {
		return nil, err
	}
	var item imageReceipt
	err := tx.QueryRow(ctx, `INSERT INTO run_image(project_id,run_id,image,created_by)
 SELECT $1,$2,$3,$4 WHERE (SELECT count(*) FROM run_image WHERE project_id=$1 AND run_id=$2)<32
 ON CONFLICT DO NOTHING RETURNING image,created_by::text,created_at`, id, run, in.Image, a.ID).Scan(&item.Image, &item.CreatedBy, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT image,created_by::text,created_at FROM run_image WHERE project_id=$1 AND run_id=$2 AND image=$3`, id, run, in.Image).Scan(&item.Image, &item.CreatedBy, &item.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, api.Fail(409, "image_limit", "每次构建最多登记 32 个镜像")
		}
	}
	return item, err
}
