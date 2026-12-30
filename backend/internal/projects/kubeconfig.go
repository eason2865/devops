package projects

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"devops/internal/api"
	"devops/internal/release/delivery"
	"github.com/jackc/pgx/v5"
)

type clusterIdentity struct {
	Server string `json:"server"`
	CA     string `json:"ca"`
}

func publicKey() (string, string) {
	data, err := os.ReadFile("/run/deployment-key/public.pem")
	if err != nil {
		return "", ""
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" {
		return "", ""
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	k, ok := key.(*rsa.PublicKey)
	if err != nil || !ok || k.Size() != 384 {
		return "", ""
	}
	sum := sha256.Sum256(block.Bytes)
	return string(data), hex.EncodeToString(sum[:])
}

func deploymentKey(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	if err := api.Require(r, tx, a, "project.manage"); err != nil {
		return nil, err
	}
	key, id := publicKey()
	if key == "" {
		return nil, api.Fail(503, "missing_key", "部署公钥未配置")
	}
	return map[string]string{"public_key": key, "kid": id}, nil
}

var fingerprint = regexp.MustCompile(`^[a-f0-9]{64}$`)

// This checks envelope structure only. The trusted deployment host authenticates
// the protected header and checks the server and CA against its own policy.
func validateConfig(token, project, address string) (clusterIdentity, bool) {
	var h struct {
		clusterIdentity
		Alg, Enc, Kid, Project, Context string
	}
	bad := clusterIdentity{}
	parts := strings.SplitN(token, ".", 6)
	if len(parts) != 5 || len(token) > 60000 || len(parts[0]) > 2500 {
		return bad, false
	}
	for i, length := range []int{0, 384, 12, 0, 16} {
		data, err := base64.RawURLEncoding.Strict().DecodeString(parts[i])
		if err != nil || len(data) == 0 || length > 0 && len(data) != length || base64.RawURLEncoding.EncodeToString(data) != parts[i] {
			return bad, false
		}
		if i == 0 {
			var keys map[string]any
			if json.Unmarshal(data, &keys) != nil || len(keys) != 7 || json.Unmarshal(data, &h) != nil {
				return bad, false
			}
		}
	}
	u, err := url.Parse(h.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || len(h.Server) > 512 || !fingerprint.MatchString(h.CA) {
		return bad, false
	}
	_, id := publicKey()
	return h.clusterIdentity, id != "" && h.Kid == id && h.Project == project && h.Context == address && h.Alg == "RSA-OAEP-256" && h.Enc == "A256GCM"
}

func releaseConfig(r *http.Request, tx pgx.Tx, a api.Actor) (any, error) {
	for _, permission := range []string{"release.view", "deployments.view", "deployments.report"} {
		if err := api.Require(r, tx, a, permission); err != nil {
			return nil, err
		}
	}
	ctx, project, release := r.Context(), r.PathValue("id"), r.PathValue("release_id")
	var sealed string
	err := tx.QueryRow(ctx, `SELECT res.sealed_config FROM release_plan p
 JOIN project_environment e ON e.project_id=p.project_id AND e.id=p.environment_id
 JOIN project_resource res ON res.project_id=e.project_id AND res.id=e.resource_id
 WHERE p.project_id=$1 AND p.id=$2 AND p.status='approved' AND p.target='production'
 AND e.target=p.target AND res.kind='kubernetes' AND res.sealed_config IS NOT NULL FOR SHARE OF p,e,res`, project, release).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "not_found", "没有可用的部署配置")
	}
	if err != nil {
		return nil, err
	}
	if err := delivery.RequirePublisher(ctx, tx, project, release, a.ID); err != nil {
		return nil, err
	}
	// Before admission, reject stale destinations. After admission, only the
	// original operator may retrieve credentials to reconcile or roll back.
	var owner *int64
	err = tx.QueryRow(ctx, `SELECT coalesce(
    (SELECT created_by FROM production_claim WHERE project_id=$1 AND release_id=$2),
    (SELECT d.created_by FROM deployment_record d JOIN release_plan p
     ON p.project_id=d.project_id AND p.id=d.release_id
     WHERE d.project_id=$1 AND d.release_id=$2 AND p.legacy_production
       AND d.action='deploy' AND d.target='production' ORDER BY d.id LIMIT 1))`, project, release).Scan(&owner)
	if err != nil {
		return nil, err
	}
	if owner == nil {
		if err := delivery.RequireCurrent(ctx, tx, project, release); err != nil {
			return nil, err
		}
		if err := delivery.RequireBatch(ctx, tx, project, release, a.ID); err != nil {
			return nil, err
		}
	} else if *owner != a.ID {
		return nil, api.Fail(403, "not_publisher", "请使用原生产部署账号")
	}
	return map[string]string{"sealed_config": sealed}, nil
}
