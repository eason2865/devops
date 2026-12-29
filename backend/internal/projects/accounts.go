package projects

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"devops/internal/api"
	"github.com/jackc/pgx/v5"
)

type issuedAccount struct {
	policyUser
	LoginToken string `json:"login_token"`
}

func (u issuedAccount) Receipt() any { return u.policyUser }

func readName(r *http.Request, tx pgx.Tx) (string, error) {
	var in struct {
		Name string `json:"display_name"`
	}
	if err := api.Decode(r, &in); err != nil {
		return "", err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", api.Fail(422, "invalid_user_name", "请输入 1 至 64 个字符的用户名称")
	}
	ctx := r.Context()
	// Serialize the name check without retroactively imposing uniqueness on provisioned users.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(869207)"); err != nil {
		return "", err
	}
	return name, nil
}

func createUser(r *http.Request, tx pgx.Tx, _ api.Actor) (any, error) {
	name, err := readName(r, tx)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	var u policyUser
	err = tx.QueryRow(ctx, `INSERT INTO principal(display_name)
        SELECT $1 WHERE NOT EXISTS(SELECT 1 FROM principal WHERE lower(display_name)=lower($1))
        RETURNING id,display_name,is_admin,active`, name).Scan(&u.ID, &u.Name, &u.Admin, &u.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(409, "user_exists", "该用户名称已被使用")
	}
	if err != nil {
		return nil, err
	}
	return issueLogin(ctx, tx, u)
}

func resetLogin(r *http.Request, tx pgx.Tx, _ api.Actor) (any, error) {
	ctx := r.Context()
	id := positive(r.PathValue("user_id"))
	var u policyUser
	err := tx.QueryRow(ctx, `SELECT id,display_name,is_admin,active FROM principal p
        WHERE id=$1 AND active AND NOT is_admin
        AND EXISTS(SELECT 1 FROM console_login WHERE principal_id=p.id) FOR UPDATE`, id).Scan(&u.ID, &u.Name, &u.Admin, &u.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, api.Fail(404, "unmanaged_login", "只能重置已启用的托管用户凭据")
	}
	if err != nil {
		return nil, err
	}
	if err = revokeAccess(ctx, tx, id); err != nil {
		return nil, err
	}
	return issueLogin(ctx, tx, u)
}

func issueLogin(ctx context.Context, tx pgx.Tx, u policyUser) (any, error) {
	var secret [32]byte
	rand.Read(secret[:])
	token := hex.EncodeToString(secret[:])
	hash := sha256.Sum256([]byte(token))
	if _, err := tx.Exec(ctx, `INSERT INTO console_login(principal_id,token_hash) VALUES($1,$2)
        ON CONFLICT(principal_id) DO UPDATE SET token_hash=excluded.token_hash`, u.ID, hash[:]); err != nil {
		return nil, err
	}
	u.Managed = true
	return issuedAccount{u, token}, nil
}

func revokeAccess(ctx context.Context, tx pgx.Tx, id int64) error {
	if _, err := tx.Exec(ctx, "DELETE FROM local_session WHERE principal_id=$1", id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE personal_token SET revoked_at=now() WHERE principal_id=$1 AND revoked_at IS NULL", id)
	return err
}
