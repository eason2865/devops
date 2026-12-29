package api

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strconv"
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

func registerLocal(m *http.ServeMux) {
	m.HandleFunc("GET /api/dev/accounts", func(w http.ResponseWriter, r *http.Request) {
		env := r.Context().Value(envKey{}).(requestEnv)
		rows, err := env.db.Query(r.Context(), "select id::text,display_name,is_admin from principal where active order by id limit 20")
		if err != nil {
			reply(w, env, nil, 0, err)
			return
		}
		accounts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[account])
		reply(w, env, Page(accounts, ""), 200, err)
	})
	m.HandleFunc("POST /api/dev/login", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID string `json:"principal_id"`
		}
		env := r.Context().Value(envKey{}).(requestEnv)
		if err := Decode(r, &in); err != nil {
			reply(w, env, nil, 0, err)
			return
		}
		id, err := strconv.ParseInt(in.ID, 10, 64)
		if err != nil || id <= 0 {
			reply(w, env, nil, 0, Fail(422, "invalid_account", "账号无效"))
			return
		}
		session(w, r, id)
	})
}

func session(w http.ResponseWriter, r *http.Request, id int64) {
	ctx := r.Context()
	env := ctx.Value(envKey{}).(requestEnv)
	cookie := &http.Cookie{Name: env.cookieName, Path: "/api", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1}
	err := pgx.BeginFunc(ctx, env.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "delete from local_session where token_hash=$1", tokenHash(r, env.cookieName)); err != nil {
			return err
		}
		if id == 0 {
			return nil
		}
		cookie.Value = rand.Text()
		cookie.MaxAge = 28800
		hash := sessionHash(cookie.Name, cookie.Value)
		var found int
		err := tx.QueryRow(ctx, `insert into local_session(token_hash,principal_id) select $1,id from principal where active and id=$2 returning 1`, hash[:], id).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			return Fail(403, "disabled", "账号不可用")
		}
		return err
	})
	if err == nil {
		http.SetCookie(w, cookie)
	}
	reply(w, env, nil, 204, err)
}
