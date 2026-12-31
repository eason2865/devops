package release

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
)

type externalImage struct {
	ID       string    `json:"id"`
	Image    string    `json:"image"`
	Evidence string    `json:"evidence"`
	Expires  time.Time `json:"expires_at"`
}

func images(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.CDRequestAccess(r, tx, a); err != nil {
		return nil, err
	}
	if err := api.RequireCDRequests(r, tx, a, []string{r.PathValue("cd_id")}); err != nil {
		return nil, err
	}
	params := r.URL.Query()
	var cursor any
	if values, ok := params["cursor"]; ok {
		if len(values) != 1 || !positiveID(values[0]) {
			return nil, api.Fail(400, "invalid_cursor", "分页游标无效")
		}
		cursor = values[0]
	}
	q := params.Get("q")
	if len(params["q"]) > 1 || !utf8.ValidString(q) || utf8.RuneCountInString(q) > 200 || strings.ContainsRune(q, 0) {
		return nil, api.Fail(400, "invalid_query", "请检查镜像搜索条件")
	}
	terms := strings.Fields(q)
	escape := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	for i, word := range terms {
		terms[i] = "%" + escape.Replace(word) + "%"
	}
	rows, err := tx.Query(r.Context(), `SELECT i.id::text,i.image,i.evidence,i.expires_at
 FROM external_image_permit i JOIN cd_pipeline c ON c.id=i.cd_id AND c.project_id=i.project_id
 JOIN project_environment e ON e.id=c.environment_id AND e.project_id=c.project_id
 JOIN project_resource res ON res.id=e.resource_id AND res.project_id=e.project_id
 WHERE i.project_id=$1 AND i.cd_id=$2 AND ($3::bigint IS NULL OR i.id<$3)
 AND concat_ws(' ', '#' || i.id::text, i.image, i.evidence) ILIKE ALL(coalesce($4::text[], '{}'))
 AND cardinality(c.prerequisite_ids)=0 AND c.enabled AND c.version=i.cd_version AND e.id=i.environment_id AND e.version=i.environment_version
 AND e.enabled AND e.target='production' AND res.enabled AND res.kind='kubernetes' AND `+delivery.PermitActive+`
 ORDER BY i.id DESC LIMIT 21`, r.PathValue("id"), r.PathValue("cd_id"), cursor, terms)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[externalImage])
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > 20 {
		items = items[:20]
		next = items[19].ID
	}
	return api.Page(items, next), nil
}

func externalDigest(r *http.Request, tx pgx.Tx, id, image string, d delivery.Snapshot) (string, error) {
	var digest string
	err := tx.QueryRow(r.Context(), `SELECT split_part(i.image,'@',2)
 FROM external_image_permit i JOIN project_environment e ON e.id=i.environment_id AND e.project_id=i.project_id
 JOIN project_resource res ON res.id=e.resource_id AND res.project_id=e.project_id
 WHERE i.project_id=$1 AND i.id=$2 AND i.image=$3 AND i.cd_id=$4 AND i.cd_version=$5
 AND i.environment_id=$6 AND i.environment_version=$7 AND res.kind='kubernetes' AND `+delivery.PermitActive+` FOR SHARE OF i`,
		r.PathValue("id"), id, image, d.CDID, d.CDVersion, d.EnvironmentID, d.EnvironmentVersion).Scan(&digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", delivery.Unavailable()
	}
	return digest, err
}
