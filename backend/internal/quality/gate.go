package quality

import (
	"context"
	"errors"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

// Only builds from a saved source can be promoted. A temporary run can
// have identical commits and artifact bytes and still be CI-only.
const ReleasableSQL = `build_run.runtime_sources IS NULL AND build_run.template_ref IN ('local-site@1','local-stack@1')`

// BuildStatusSQL is evaluated against the outer build_run. Select the latest
// matching report before evaluating its result; a prior pass cannot mask a failure.
const BuildStatusSQL = `COALESCE((
    SELECT CASE WHEN c.digest_ok AND c.archive_ok AND (c.html_ok OR build_run.template_ref='local-archive@1') THEN 'passed' ELSE 'failed' END
    FROM artifact_check c
    WHERE c.project_id=build_run.project_id AND c.run_id=build_run.id
      AND c.artifact_digest=build_run.artifact_digest
    ORDER BY c.id DESC LIMIT 1
), 'unchecked')`

// RequirePassed pins the successful build through commit. Check creation takes
// a conflicting lock on that row. A separate READ COMMITTED statement then sees
// the latest report even if this transaction had to wait for a check to finish.
// A new request has no expected digest yet; later steps must supply the pinned one.
func RequirePassed(ctx context.Context, tx pgx.Tx, project string, run int64, expected string) (string, error) {
	var digest, bundle string
	err := tx.QueryRow(ctx, `SELECT artifact_digest,bundle_status FROM build_run
		WHERE project_id=$1 AND id=$2 AND status='succeeded' AND `+ReleasableSQL+`
			AND ($3='' OR artifact_digest=$3) FOR SHARE`, project, run, expected).Scan(&digest, &bundle)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", api.Fail(404, "missing_artifact", "未找到可发布的成功构建")
	}
	if err != nil {
		return "", err
	}
	if bundle != "retained" {
		return "", api.Fail(409, "bundle_expired", "编译包已进入清理流程，无法发布，请重新构建")
	}
	var status string
	if err := tx.QueryRow(ctx, "SELECT "+BuildStatusSQL+" FROM build_run WHERE project_id=$1 AND id=$2", project, run).Scan(&status); err != nil {
		return "", err
	}
	switch status {
	case "passed":
		return digest, nil
	case "unchecked":
		return "", api.Fail(409, "check_required", "该制品尚未复检，请先在质量报告中完成复检")
	default:
		return "", api.Fail(409, "check_failed", "该制品最近一次复检未通过，请查看质量报告")
	}
}
