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

	"net/http"
	"slices"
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
	secure     bool
}

func serve(db *pgxpool.Pool, m *http.ServeMux, host origin) http.Handler {
	cookieName := "devops_staging"
	if host != "" {
		cookieName = "__Secure-devops"
	}
	registerCommon(m)
	registerPAT(m)
	registerRules(m)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env := requestEnv{db, rand.Text(), cookieName, host != ""}
		w.Header().Set("X-Request-ID", env.rid)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !host.allows(r) {
			reply(w, env, nil, 0, Fail(403, "invalid_host", "请求来源无效"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/openapi/") {
			r = external(r, m)
			if r == nil {
				reply(w, env, nil, 0, Fail(404, "not_found", "接口不存在"))
				return
			}
		} else if r.Method != "GET" && r.Method != "HEAD" && (r.Header.Get("X-Requested-With") != "fetch" || r.Header.Get("Sec-Fetch-Site") == "cross-site") {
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
	for _, param := range []string{"id", "cd_id", "resource_id", "repository_id", "environment_id", "pipeline_id", "member_id", "artifact_id", "run_id", "plan_id", "release_id", "token_id", "user_id", "notice_id", "rule_id"} {
		if raw := r.PathValue(param); raw != "" {
			n, e := strconv.ParseInt(raw, 10, 64)
			if e != nil || n <= 0 || strconv.FormatInt(n, 10) != raw {
				return nil, 0, Fail(400, "invalid_id", "资源编号格式无效")
			}
		}
	}
	read := r.Method == "GET" || r.Method == "HEAD"
	// MaxBytesReader bounds this copy. Never hold a pool connection or an
	// authenticated session lock while waiting for the client to send data.
	var body []byte
	var bodyErr error
	if !read {
		body, bodyErr = io.ReadAll(r.Body)
	}
	tx, err := env.db.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(ctx)
	a, err := authenticate(r, tx, env.cookieName)
	if err != nil {
		return nil, 0, err
	}
	op := r.Method + " " + r.URL.Path
	if IsExternal(r) {
		op = r.Method + " " + r.Context().Value(externalKey{}).(string)
		if err := checkRules(r, tx); err != nil {
			var denial *problem
			if errors.As(err, &denial) && denial.Status == http.StatusForbidden {
				if auditErr := auditAndCommit(ctx, tx, env.rid, a.ID, op, denial.Status); auditErr != nil {
					return nil, 0, auditErr
				}
			}
			return nil, 0, err
		}
	}
	if read && !strings.HasSuffix(r.Pattern, "/download") {
		d, e := h(r, tx, a)
		if e == nil && len(r.Header.Values("Authorization")) > 0 {
			e = tx.Commit(ctx)
		}
		return d, 200, e
	}
	sub, err := tx.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	var data any
	status := http.StatusOK
	if read {
		// Commit an authorization audit before sending any artifact bytes.
		data, err = h(r, sub, a)
	} else if bodyErr != nil {
		err = Fail(413, "invalid_body", "请求过大或无法读取")
	} else {
		data, status, err = write(r, sub, a, op, h, body)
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
	if e := auditAndCommit(ctx, tx, env.rid, a.ID, op, status); e != nil {
		return nil, 0, e
	}
	return data, status, err
}

func auditAndCommit(ctx context.Context, tx pgx.Tx, requestID string, actorID int64, operation string, status int) error {
	if _, err := tx.Exec(ctx, "insert into audit_event(request_id,actor_id,operation,status) values($1,$2,$3,$4)", requestID, actorID, operation, status); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func write(r *http.Request, tx pgx.Tx, a Actor, op string, h Handler, body []byte) (any, int, error) {
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	if len(r.Header.Values("Idempotency-Key")) != 1 || strings.TrimSpace(key) == "" || len(key) > 128 {
		return nil, 0, Fail(400, "invalid_key", "请提供幂等键")
	}
	// A replay must not silently drop additional version preconditions.
	if len(r.Header.Values("If-Match")) > 1 {
		return nil, 0, Fail(422, "invalid_version", "成员版本格式无效")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	precondition := r.Header.Get("If-Match")
	if r.Pattern == "DELETE /api/projects/{id}/repositories/{repository_id}" {
		precondition += "\x00" + r.URL.RawQuery
	}
	sum := sha256.Sum256(append([]byte(precondition+"\x00"), body...))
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
		if err == nil && (r.Pattern == "POST /api/projects/{id}/runs" || r.Pattern == "POST /api/projects/{id}/runs/{run_id}/rerun") {
			// A rerun's request body carries no pipeline ID. Use the original
			// receipt, including when the pipeline has since been archived.
			var receipt struct {
				ID string `json:"id"`
			}
			if err = json.Unmarshal(result, &receipt); err == nil {
				err = requireRunReplay(r, tx, a, receipt.ID)
			}
		}
		if err == nil && (r.Pattern == "POST /api/projects/{id}/releases" || r.Pattern == "POST /api/projects/{id}/release_plans") {
			err = requireCDReplay(r, tx, a, result)
		}
		// A reservation grants permission to start a rollout. The original
		// operation ID is durable, but its quality and release gates can close.
		if err == nil && r.Pattern == "POST /api/projects/{id}/releases/{release_id}/claim" {
			fresh, checkErr := h(r, tx, a)
			return fresh, status, checkErr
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
		case "POST /api/projects/{id}/repositories/{repository_id}/probe", "POST /api/projects/{id}/repositories/{repository_id}/sync", "POST /api/projects/{id}/runs", "POST /api/projects/{id}/runs/{run_id}/rerun":
			status = 202
		case "POST /api/projects/{id}/runs/{run_id}/cancel", "POST /api/projects/{id}/releases/{release_id}/review",
			"POST /api/projects/{id}/releases/{release_id}/withdraw", "POST /api/projects/{id}/release_plans/{plan_id}/withdraw":
			status = 200
		}
	case "DELETE":
		status = 204
	}
	b, err := json.Marshal(receiptData(data))
	if err != nil {
		return nil, 0, err
	}
	// Reap only expired, unlocked receipts in bounded batches. A concurrent
	// renewal must retain its reservation even when the previous TTL elapsed.
	_, err = tx.Exec(ctx, `WITH expired AS (
    SELECT actor_id,operation,key FROM request_key WHERE expires_at<=now()
    ORDER BY expires_at LIMIT 32 FOR UPDATE SKIP LOCKED
), cleanup AS (
    DELETE FROM request_key r USING expired e
    WHERE (r.actor_id,r.operation,r.key)=(e.actor_id,e.operation,e.key)
)
UPDATE request_key SET status=$4,result=$5 WHERE actor_id=$1 AND operation=$2 AND key=$3`, a.ID, op, key, status, b)
	return data, status, err
}
func canReplay(r *http.Request, tx pgx.Tx, a Actor) error {
	switch r.Pattern {
	case "PATCH /api/me/tokens/{token_id}", "POST /api/me/tokens", "DELETE /api/me/tokens/{token_id}", "POST /api/notices/read":
		return nil
	}
	if r.URL.Path == "/api/projects" || strings.HasPrefix(r.URL.Path, "/api/admin/") || strings.HasPrefix(r.URL.Path, "/api/announcements") {
		if a.Admin {
			return nil
		}
		return Fail(403, "forbidden", "需要平台管理权限")
	}
	var permission string
	switch r.Pattern {
	case "PATCH /api/projects/{id}/ci_access/{ci}", "PATCH /api/projects/{id}/ci_edit_access/{ci}":
		return Require(r, tx, a, "project.manage", "pipeline.view")
	case "POST /api/projects/{id}/runs", "POST /api/projects/{id}/runs/{run_id}/rerun":
		if err := LockCIRun(r, tx); err != nil {
			return err
		}
		if r.PathValue("run_id") != "" {
			return Require(r, tx, a, "pipeline.view", "pipeline.run", "pipeline.rerun")
		}
		return Require(r, tx, a, "pipeline.view", "pipeline.run")
	case "POST /api/projects/{id}/runs/{run_id}/cancel":
		permission = "pipeline.cancel"
	case "POST /api/projects/{id}/cd_pipelines", "PATCH /api/projects/{id}/cd_pipelines/{cd_id}":
		return CDWriteAccess(r, tx, a)
	case "PATCH /api/projects/{id}/cd_edit_access/{cd_id}", "PATCH /api/projects/{id}/cd_request_access/{cd_id}":
		return Require(r, tx, a, "project.manage", "release.view")
	case "DELETE /api/projects/{id}/pipelines/{pipeline_id}/source", "PATCH /api/projects/{id}/variables", "POST /api/projects/{id}/repositories", "PATCH /api/projects/{id}/repositories/{repository_id}",
		"DELETE /api/projects/{id}/repositories/{repository_id}", "POST /api/projects/{id}/repositories/{repository_id}/probe", "POST /api/projects/{id}/repositories/{repository_id}/sync",
		"POST /api/projects/{id}/resources/{resource_id}/probe", "POST /api/projects/{id}/resources", "PATCH /api/projects/{id}/resources/{resource_id}", "POST /api/projects/{id}/environments", "PATCH /api/projects/{id}/environments/{environment_id}", "PATCH /api/projects/{id}", "PATCH /api/projects/{id}/git":
		permission = "project.manage"
	case "PATCH /api/projects/{id}/pipeline", "POST /api/projects/{id}/pipelines", "PATCH /api/projects/{id}/pipelines/{pipeline_id}":
		_, permissions, err := CIWriteAccess(r, tx, a)
		if err != nil || r.Method != http.MethodPost {
			return err
		}
		// Only creation can also reserve independent repository sources.
		var input struct {
			Source json.RawMessage `json:"source"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			return Fail(409, "idempotency_conflict", "同一请求键的内容已改变")
		}
		if input.Source != nil && !slices.Contains(permissions, "project.manage") {
			return Fail(403, "forbidden", "当前账号没有仓库管理权限。")
		}
		return nil
	case "POST /api/projects/{id}/checks":
		permission = "checks.run"
	case "POST /api/projects/{id}/release_plans", "POST /api/projects/{id}/releases":
		return CDRequestAccess(r, tx, a)
	case "POST /api/projects/{id}/releases/{release_id}/withdraw", "POST /api/projects/{id}/release_plans/{plan_id}/withdraw":
		permission = "release.create"
	case "POST /api/projects/{id}/releases/{release_id}/claim", "POST /api/projects/{id}/deployments", "POST /api/projects/{id}/runs/{run_id}/images":
		permission = "deployments.report"
	case "POST /api/projects/{id}/releases/{release_id}/review":
		permission = "release.approve"
	case "POST /api/projects/{id}/members", "PATCH /api/projects/{id}/members/{member_id}", "DELETE /api/projects/{id}/members/{member_id}":
		permission = "members.manage"
	case "POST /api/projects/{id}/announcements", "DELETE /api/projects/{id}/announcements/{notice_id}":
		permission = "announcement.manage"
	default:
		return Fail(403, "forbidden", "无法复核请求权限")
	}
	return Require(r, tx, a, permission)
}
