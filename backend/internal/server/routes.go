package server

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"devops/internal/api"
	"devops/internal/build"
	"devops/internal/deployments"
	"devops/internal/insights"
	"devops/internal/notice"
	"devops/internal/projects"
	"devops/internal/quality"
	"devops/internal/release"
	"github.com/jackc/pgx/v5"
)

func download(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	pid, pErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	rid, rErr := strconv.ParseInt(r.PathValue("artifact_id"), 10, 64)
	missing := api.Fail(404, "not_found", "制品不存在或不可见")
	if pErr != nil || rErr != nil {
		return nil, missing
	}
	access, err := api.ProjectGrants(r.Context(), tx, pid, a.ID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !slices.Contains(access, "artifact.download") {
		return nil, missing
	}
	if err != nil {
		return nil, err
	}
	var data api.Zip
	err = tx.QueryRow(r.Context(), `SELECT artifact FROM build_run
 WHERE project_id=$1 AND id=$2 AND status='succeeded'`, pid, rid).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missing
	}
	return data, err
}

func Endpoints() *http.ServeMux {
	m := http.NewServeMux()
	projects.Register(m)
	notice.Register(m)
	deployments.Register(m)
	release.Register(m)
	quality.Register(m)
	insights.Register(m)
	build.Register(m)
	api.Handle(m, "GET /api/projects/{id}/artifacts/{artifact_id}/download", download)
	return m
}
