package delivery

import (
	"context"
	"errors"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

const PermitActive = "i.revoked_at IS NULL AND i.expires_at > clock_timestamp()"

func Unavailable() error {
	return api.Fail(409, "external_image_unavailable", "外部镜像许可已失效或与发布目标不匹配")
}

// The immutable composite FK pins this permit to the plan's exact image and
// destination. Serialize admission with revocation, even after approval.
func RequirePermit(ctx context.Context, tx pgx.Tx, project string, permit int64) error {
	var id int64
	err := tx.QueryRow(ctx, `SELECT i.id FROM external_image_permit i WHERE i.project_id=$1 AND i.id=$2 AND `+PermitActive+` FOR SHARE`, project, permit).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Unavailable()
	}
	return err
}
