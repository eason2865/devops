package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func registerPAT(m *http.ServeMux) {
	Handle(m, "GET /api/me/tokens", listPAT)
	Handle(m, "POST /api/me/tokens", createPAT)
	Handle(m, "PATCH /api/me/tokens/{token_id}", renamePAT)
	Handle(m, "DELETE /api/me/tokens/{token_id}", revokePAT)
}

type tokenMetadata struct {
	ID         int64      `json:"id,string"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

type issuedPAT struct {
	tokenMetadata
	Token string `json:"token"`
}

func (p issuedPAT) Receipt() any { return p.tokenMetadata }

// A replay must never disclose credentials, even to the original issuer.
func receiptData(data any) any {
	if redacted, ok := data.(interface{ Receipt() any }); ok {
		return redacted.Receipt()
	}
	return data
}

const tokenFields = "id,name,created_at,expires_at,last_used_at,revoked_at"

func positivePATID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0 && strconv.FormatInt(id, 10) == s
}

func listPAT(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
	var before *int64
	if values, ok := r.URL.Query()["cursor"]; ok {
		id, valid := positivePATID(values[0])
		if !valid || len(values) != 1 {
			return nil, Fail(400, "invalid_cursor", "分页游标无效")
		}
		before = &id
	}
	params := r.URL.Query()
	name, status := strings.TrimSpace(params.Get("q")), params.Get("status")
	invalid := Fail(422, "invalid_query", "请检查令牌搜索条件")
	if len(params["q"]) > 1 || len(params["status"]) > 1 || utf8.RuneCountInString(name) > 40 || strings.ContainsRune(name, 0) {
		return nil, invalid
	}
	switch status {
	case "", "active", "expired", "revoked":
	default:
		return nil, invalid
	}
	const size = 20
	rows, err := tx.Query(r.Context(), "SELECT "+tokenFields+` FROM personal_token
		WHERE principal_id=$1 AND ($2::bigint IS NULL OR id<$2)
          AND ($4='' OR strpos(lower(name),lower($4))>0)
          AND ($5='' OR ($5='revoked' AND revoked_at IS NOT NULL)
            OR (revoked_at IS NULL AND (($5='active' AND expires_at>now()) OR ($5='expired' AND expires_at<=now()))))
          ORDER BY id DESC LIMIT $3`, a.ID, before, size+1, name, status)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[tokenMetadata])
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > size {
		items = items[:size]
		next = strconv.FormatInt(items[size-1].ID, 10)
	}
	return Page(items, next), nil
}

func createPAT(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
	defaultDays := 90
	in := struct {
		Name string `json:"name"`
		Days *int   `json:"expires_in_days"`
	}{Days: &defaultDays}
	if err := Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Days == nil || *in.Days < 1 || *in.Days > 999999 || !validTokenName(in.Name) {
		return nil, Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	secret := "pat_" + base64.RawURLEncoding.EncodeToString(random[:])
	hash := sha256.Sum256([]byte(secret))
	rows, err := tx.Query(r.Context(), `INSERT INTO personal_token
		(principal_id,name,token_hash,expires_at)
		VALUES($1,$2,$3,now()+$4::int*interval '24 hours')
		RETURNING `+tokenFields, a.ID, in.Name, hash[:], *in.Days)
	if err != nil {
		return nil, err
	}
	item, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[tokenMetadata])
	if err != nil {
		return nil, err
	}
	return issuedPAT{item, secret}, nil
}

func validTokenName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 40 && strings.IndexFunc(name, unicode.IsControl) < 0
}

// Names are metadata. A rename never rotates the secret or extends its lifetime.
func renamePAT(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := Decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if !validTokenName(in.Name) {
		return nil, Fail(422, "invalid_input", "请检查请求字段与格式")
	}
	rows, err := tx.Query(r.Context(), `UPDATE personal_token SET name=$3
        WHERE id=$1 AND principal_id=$2 AND revoked_at IS NULL RETURNING `+tokenFields, r.PathValue("token_id"), a.ID, in.Name)
	if err != nil {
		return nil, err
	}
	item, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[tokenMetadata])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, Fail(404, "not_found", "请求的资源不存在或不可见。")
	}
	return item, err
}

func revokePAT(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
	tag, err := tx.Exec(r.Context(), `UPDATE personal_token SET revoked_at=coalesce(revoked_at,clock_timestamp())
		WHERE id=$1 AND principal_id=$2`, r.PathValue("token_id"), a.ID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, Fail(404, "not_found", "请求的资源不存在或不可见。")
	}
	return nil, nil
}

func authenticate(r *http.Request, tx pgx.Tx, cookieName string) (Actor, error) {
	var a Actor
	ctx := r.Context()
	auth := r.Header.Values("Authorization")
	if !isExternal(r) {
		if len(auth) > 0 {
			return Actor{}, Fail(401, "invalid_token", "登录令牌无效")
		}
		lock := " FOR SHARE OF p,s"
		err := tx.QueryRow(ctx, `SELECT p.id,p.is_admin FROM local_session s JOIN principal p ON p.id=s.principal_id
			WHERE token_hash=$1 AND s.expires_at>now() AND active`+lock, tokenHash(r, cookieName)).Scan(&a.ID, &a.Admin)
		if errors.Is(err, pgx.ErrNoRows) {
			return Actor{}, Fail(401, "login_required", "请先登录")
		}
		return a, err
	}
	// The external API is bearer-only. Never use a session cookie as fallback.
	if len(auth) != 1 {
		return Actor{}, Fail(401, "invalid_token", "登录令牌无效")
	}
	return authenticatePAT(r, tx, auth[0])
}

func authenticatePAT(r *http.Request, tx pgx.Tx, authorization string) (Actor, error) {
	ctx := r.Context()
	var a Actor
	unauthorized := Fail(401, "invalid_token", "登录令牌无效")
	scheme, secret, ok := strings.Cut(authorization, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(secret) != 47 || !strings.HasPrefix(secret, "pat_") {
		return Actor{}, unauthorized
	}
	hash := sha256.Sum256([]byte(secret))
	// Serialize revocations and account changes with admitted requests.
	// Resolve the owner live, then the route checks current project grants.
	err := tx.QueryRow(ctx, `SELECT p.id,p.is_admin FROM personal_token t
		JOIN principal p ON p.id=t.principal_id
		WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp() AND p.active
		FOR NO KEY UPDATE OF t FOR SHARE OF p`, hash[:]).Scan(&a.ID, &a.Admin)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, unauthorized
	}
	if err != nil {
		return Actor{}, err
	}
	tag, err := tx.Exec(ctx, `UPDATE personal_token SET last_used_at=clock_timestamp()
		WHERE token_hash=$1 AND expires_at>clock_timestamp() AND revoked_at IS NULL`, hash[:])
	if err != nil {
		return Actor{}, err
	}
	if tag.RowsAffected() == 0 {
		return Actor{}, unauthorized
	}
	return a, nil
}
