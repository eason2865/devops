package main

import (
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"devops/internal/api"
	"strconv"
)

func download(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	pid, pErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
	rid, rErr := strconv.ParseInt(r.PathValue("artifact_id"), 10, 64)
	missing := api.Fail(404, "not_found", "制品不存在或不可见")
	if pErr != nil || rErr != nil {
		return nil, missing
	}
	var data api.Zip
	err := tx.QueryRow(r.Context(), `select b.artifact from build_run b join member m on m.project_id=b.project_id
 where b.project_id=$1 and b.id=$2 and b.status='succeeded' and m.principal_id=$3
 and m.roles && array['developer','tester','publisher'] for share of m`, pid, rid, a.ID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, missing
	}
	return data, err
}
