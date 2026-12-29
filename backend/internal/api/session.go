package api

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func tokenHash(r *http.Request, cookieName string) []byte {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil
	}
	return sessionHash(cookieName, c.Value)
}
func sessionHash(name, value string) []byte {
	h := sha256.Sum256([]byte(name + "\x00" + value))
	return h[:]
}

type account struct {
	ID    string `json:"id"`
	Name  string `json:"display_name"`
	Admin bool   `json:"is_admin"`
}

func registerCommon(m *http.ServeMux) {
	Handle(m, "GET /api/me", func(r *http.Request, tx pgx.Tx, a Actor) (any, error) {
		var x account
		err := tx.QueryRow(r.Context(), "select id::text,display_name,is_admin from principal where id=$1", a.ID).Scan(&x.ID, &x.Name, &x.Admin)
		return x, err
	})
	m.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) { session(w, r, 0) })
	m.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		env := r.Context().Value(envKey{}).(requestEnv)
		if _, err := env.db.Exec(r.Context(), "select id from build_run limit 0"); err != nil {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	})
}

func session(w http.ResponseWriter, r *http.Request, id int64) {
	startSession(w, r, id, nil)
}

func startSession(w http.ResponseWriter, r *http.Request, id int64, key []byte) {
	err := issueSession(w, r, id, key)
	reply(w, r.Context().Value(envKey{}).(requestEnv), nil, 204, err)
}
func issueSession(w http.ResponseWriter, r *http.Request, id int64, key []byte) error {
	ctx := r.Context()
	env := ctx.Value(envKey{}).(requestEnv)
	cookie := &http.Cookie{Name: env.cookieName, Path: "/api", HttpOnly: true, Secure: env.secure, SameSite: http.SameSiteStrictMode, MaxAge: -1}
	err := pgx.BeginFunc(ctx, env.db, func(tx pgx.Tx) error {
		// Lock the principal before touching sessions, in the same order as reset.
		if key != nil {
			err := tx.QueryRow(ctx, "SELECT principal_id FROM console_login WHERE token_hash=$1", key).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return Fail(401, "invalid_token", "登录令牌无效")
			}
			if err != nil {
				return err
			}
		}
		if id != 0 {
			var active bool
			err := tx.QueryRow(ctx, "SELECT active FROM principal WHERE id=$1 FOR SHARE", id).Scan(&active)
			if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
				return Fail(403, "disabled", "账号不可用")
			}
			if err != nil {
				return err
			}
			if key != nil {
				// A concurrent reset might have completed while we waited for the lock.
				var valid bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM console_login WHERE principal_id=$1 AND token_hash=$2)", id, key).Scan(&valid); err != nil {
					return err
				}
				if !valid {
					return Fail(401, "invalid_token", "登录令牌无效")
				}
			}
		}
		// Revoke the caller's session first. Cleanup must not wait on sessions
		// in use, or acquire locks that another logout needs before this one.
		if old := tokenHash(r, env.cookieName); old != nil {
			if _, err := tx.Exec(ctx, "DELETE FROM local_session WHERE token_hash=$1", old); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM local_session WHERE token_hash IN (
            SELECT token_hash FROM local_session WHERE expires_at<=now()
            ORDER BY expires_at LIMIT 32 FOR UPDATE SKIP LOCKED
        )`); err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		cookie.Value = rand.Text()
		cookie.MaxAge = 28800
		hash := sessionHash(cookie.Name, cookie.Value)
		_, err := tx.Exec(ctx, "INSERT INTO local_session(token_hash,principal_id) VALUES ($1,$2)", hash[:], id)
		return err
	})
	if err == nil {
		http.SetCookie(w, cookie)
	}
	return err
}
