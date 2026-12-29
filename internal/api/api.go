package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Zip []byte
type envKey struct{}
type requestEnv struct {
	db         *pgxpool.Pool
	rid        string
	cookieName string
}

func Local(db *pgxpool.Pool, m *http.ServeMux) http.Handler {
	registerLocal(m)
	return serve(db, m, "cicd_local")
}

func serve(db *pgxpool.Pool, m *http.ServeMux, cookieName string) http.Handler {
	registerCommon(m)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env := requestEnv{db, rand.Text(), cookieName}
		w.Header().Set("X-Request-ID", env.rid)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		host, _, e := net.SplitHostPort(r.Host)
		if e != nil {
			host = r.Host
		}
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			reply(w, env, nil, 0, Fail(403, "invalid_host", "仅限本机访问"))
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" && (r.Header.Get("X-Requested-With") != "fetch" || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
			reply(w, env, nil, 0, Fail(403, "csrf", "请求来源无效"))
			return
		}
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), envKey{}, env), 8*time.Second)
		defer cancel()
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		m.ServeHTTP(w, r.WithContext(ctx))
	})
}
func reply(w http.ResponseWriter, env requestEnv, data any, status int, err error) {
	if file, ok := data.(Zip); ok && err == nil {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", "attachment; filename=site.zip")
		_, _ = w.Write(file)
		return
	}
	body := map[string]any{"request_id": env.rid}
	if err != nil {
		var p *problem
		if !errors.As(err, &p) {
			log.Printf("request %s: %T", env.rid, err)
			p = &problem{500, "internal", "请求失败，请根据请求编号排查"}
		}
		status = p.Status
		body["error"] = p
	} else {
		body["data"] = data
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if status != 204 {
		_ = json.NewEncoder(w).Encode(body)
	}
}
func Handle(m *http.ServeMux, pattern string, h Handler) {
	m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		env := r.Context().Value(envKey{}).(requestEnv)
		data, status, err := execute(r, env, h)
		reply(w, env, data, status, err)
	})
}
func execute(r *http.Request, env requestEnv, h Handler) (any, int, error) {
	ctx := r.Context()
	for _, param := range []string{"id", "member_id", "artifact_id", "run_id"} {
		if raw := r.PathValue(param); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || n <= 0 || strconv.FormatInt(n, 10) != raw {
				return nil, 0, Fail(400, "invalid_id", "资源编号格式无效")
			}
		}
	}
	tx, err := env.db.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	var a Actor
	err = tx.QueryRow(ctx, `select p.id,p.is_admin from local_session s join principal p on p.id=s.principal_id where token_hash=$1 and s.expires_at>now() and active for share of p,s`, tokenHash(r, env.cookieName)).Scan(&a.ID, &a.Admin)
	if errors.Is(err, pgx.ErrNoRows) {
		err = Fail(401, "login_required", "请先登录")
	}
	if err != nil {
		return nil, 0, err
	}
	read := r.Method == "GET" || r.Method == "HEAD"
	if read && !strings.HasSuffix(r.Pattern, "/download") {
		d, e := h(r, tx, a)
		return d, 200, e
	}
	op := r.Method + " " + r.URL.Path
	sub, err := tx.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	var data any
	status := http.StatusOK
	if read {
		// Commit an authorization audit before sending any artifact bytes.
		data, err = h(r, sub, a)
	} else {
		data, status, err = write(r, sub, a, op, h)
	}
	if err != nil {
		if e := sub.Rollback(ctx); e != nil {
			return nil, 0, e
		}
		var p *problem
		if !errors.As(err, &p) {
			return nil, 0, err
		}
		status = p.Status
	} else if e := sub.Commit(ctx); e != nil {
		return nil, 0, e
	}
	if _, e := tx.Exec(ctx, "insert into audit_event(request_id,actor_id,operation,status) values($1,$2,$3,$4)", env.rid, a.ID, op, status); e != nil {
		return nil, 0, e
	}
	if e := tx.Commit(ctx); e != nil {
		return nil, 0, e
	}
	return data, status, err
}
func write(r *http.Request, tx pgx.Tx, a Actor, op string, h Handler) (any, int, error) {
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	if len(key) == 0 || len(key) > 128 {
		return nil, 0, Fail(400, "invalid_key", "请提供幂等键")
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, 0, Fail(413, "invalid_body", "请求过大或无法读取")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	sum := sha256.Sum256(append([]byte(r.Header.Get("If-Match")+"\x00"), body...))
	// Reserve the receipt before calling the handler. Concurrent duplicates wait for commit.
	tag, err := tx.Exec(ctx, `insert into request_key(actor_id,operation,key,input_hash) values($1,$2,$3,$4)
 on conflict(actor_id,operation,key) do update set input_hash=excluded.input_hash,expires_at=excluded.expires_at,status=null,result=null
 where request_key.expires_at<=now()`, a.ID, op, key, sum[:])
	if err != nil {
		return nil, 0, err
	}
	if tag.RowsAffected() == 0 {
		if err := canReplay(r, tx, a); err != nil {
			return nil, 0, err
		}
		var hash []byte
		var result json.RawMessage
		var status int
		err = tx.QueryRow(ctx, "select input_hash,result,status from request_key where actor_id=$1 and operation=$2 and key=$3", a.ID, op, key).Scan(&hash, &result, &status)
		if err == nil && !bytes.Equal(hash, sum[:]) {
			return nil, 0, Fail(409, "idempotency_conflict", "同一请求键的内容已改变")
		}
		return result, status, err
	}
	data, err := h(r, tx, a)
	if err != nil {
		return nil, 0, err
	}
	status := 200
	switch r.Method {
	case "POST":
		status = 201
		switch r.Pattern {
		case "POST /api/projects/{id}/runs", "POST /api/projects/{id}/runs/{run_id}/rerun":
			status = 202
		case "POST /api/projects/{id}/runs/{run_id}/cancel":
			status = 200
		}
	case "DELETE":
		status = 204
	}
	b, err := json.Marshal(data)
	if err != nil {
		return nil, 0, err
	}
	_, err = tx.Exec(ctx, "update request_key set status=$4,result=$5 where actor_id=$1 and operation=$2 and key=$3", a.ID, op, key, status, b)
	return data, status, err
}
func canReplay(r *http.Request, tx pgx.Tx, a Actor) error {
	if r.URL.Path == "/api/projects" {
		if a.Admin {
			return nil
		}
		return Fail(403, "forbidden", "需要平台管理权限")
	}
	var roles []string
	err := tx.QueryRow(r.Context(), "select roles from member where project_id=$1 and principal_id=$2 for share", r.PathValue("id"), a.ID).Scan(&roles)
	if errors.Is(err, pgx.ErrNoRows) {
		return Fail(404, "not_found", "项目不存在或不可见")
	}
	if err != nil {
		return err
	}
	var role string
	switch r.Pattern {
	case "POST /api/projects/{id}/runs", "POST /api/projects/{id}/runs/{run_id}/rerun", "POST /api/projects/{id}/runs/{run_id}/cancel":
		role = "developer"
	case "POST /api/projects/{id}/members", "PATCH /api/projects/{id}/members/{member_id}", "DELETE /api/projects/{id}/members/{member_id}":
		role = "maintainer"
	default:
		return Fail(403, "forbidden", "无法复核请求权限")
	}
	for _, v := range roles {
		if v == role {
			return nil
		}
	}
	return Fail(403, "forbidden", "操作权限已变更")
}
