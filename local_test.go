package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"devops/internal/build"
	"devops/internal/testdb"
)

func TestDeliveryFlow(t *testing.T) {
	p := testdb.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := p.Exec(ctx, "insert into principal(display_name,is_admin) values ('admin',true),('maintainer',false),('developer',false)")
	if err != nil {
		t.Fatal(err)
	}
	handler := routes(p)
	call := func(cookie *http.Cookie, method, path, input, key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(input))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if key != "" {
			r.Header.Set("X-Requested-With", "fetch")
			r.Header.Set("Idempotency-Key", key)
		}
		r.Header.Set("If-Match", `"1"`)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	want := func(w *httptest.ResponseRecorder, status int) *httptest.ResponseRecorder {
		t.Helper()
		if w.Code != status {
			t.Fatalf("want %d got %d: %s", status, w.Code, w.Body)
		}
		return w
	}
	login := func(id int) *http.Cookie {
		w := want(call(nil, "POST", "/api/dev/login", fmt.Sprintf(`{"principal_id":"%d"}`, id), "local"), 204)
		return w.Result().Cookies()[0]
	}
	want(call(nil, "GET", "/api/me", "", ""), 401)
	want(call(nil, "POST", "/api/dev/login", "", ""), 403)
	admin, owner, dev := login(1), login(2), login(3)
	const project = `{"name":"交付","slug":"ship","maintainer_id":"2"}`
	want(call(admin, "POST", "/api/projects", project, "create"), 201)
	want(call(admin, "POST", "/api/projects", project, "create"), 201)
	want(call(admin, "POST", "/api/projects", strings.Replace(project, "ship", "ship2", 1), "create"), 409)
	const base = "/api/projects/1"
	want(call(admin, "GET", base+"/members", "", ""), 404)
	want(call(owner, "POST", base+"/members", `{"principal_id":"3","roles":["developer"]}`, "invite"), 201)
	const input = `{"template_ref":"static-site@1","source_ref":"sample-site@main"}`
	want(call(owner, "POST", base+"/runs", input, "no"), 403)
	out := make(chan *httptest.ResponseRecorder, 8)
	for i := 0; i < cap(out); i++ {
		go func() { out <- call(dev, "POST", base+"/runs", input, "once") }()
	}
	for i := 0; i < cap(out); i++ {
		want(<-out, 202)
	}
	want(call(dev, "POST", "/api/projects/01/runs", input, "once"), 400)
	var n int
	if err := p.QueryRow(ctx, "select count(*) from build_run").Scan(&n); err != nil || n != 1 {
		t.Fatalf("duplicate runs %d %v", n, err)
	}
	done := make(chan error, 1)
	go func() { done <- build.Work(ctx, p) }()
	defer func() { cancel(); <-done }()
	var digest string
	deadline := time.Now().Add(5 * time.Second)
	for digest == "" && time.Now().Before(deadline) {
		if err := p.QueryRow(ctx, "select artifact_digest from build_run where id=1").Scan(&digest); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	const url = base + "/artifacts/1/download"
	w := want(call(dev, "GET", url, "", ""), 200)
	b := w.Body.Bytes()
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) != 1 || digest != fmt.Sprintf("sha256:%x", sha256.Sum256(b)) {
		t.Fatalf("ZIP verification failed %q %v", digest, err)
	}
	want(call(owner, "GET", url, "", ""), 404)
	const rerun = base + "/runs/1/rerun"
	const reason = `{"reason":"重新构建同一份源码"}`
	for i := 0; i < 2; i++ {
		want(call(dev, "POST", rerun, reason, "repeat"), 202)
	}
	if err := p.QueryRow(ctx, "select count(*) from build_run").Scan(&n); err != nil || n != 2 {
		t.Fatalf("duplicate rebuilds %d %v", n, err)
	}
	want(call(owner, "PATCH", base+"/members/2", `{"roles":["observer"]}`, "revoke"), 200)
	want(call(dev, "POST", rerun, reason, "repeat"), 403)
	want(call(owner, "PATCH", base+"/members/2", `{"roles":["developer"]}`, "stale"), 412)
	want(call(dev, "POST", base+"/runs", input, "once"), 403)
	want(call(dev, "GET", url, "", ""), 404)
	if err := p.QueryRow(ctx, "select count(*) from audit_event where operation=$1", "GET "+url).Scan(&n); err != nil || n != 3 {
		t.Fatalf("missing download audit %d %v", n, err)
	}
	want(call(dev, "POST", "/api/auth/logout", "", "end"), 204)
	want(call(dev, "GET", "/api/me", "", ""), 401)
	if err := p.QueryRow(ctx, "select count(*) from audit_event where status=403").Scan(&n); err != nil || n < 2 {
		t.Fatalf("missing denial audit %d %v", n, err)
	}
}

func TestHealthSignals(t *testing.T) {
	p := testdb.New(t)
	h := routes(p)
	check := func(path string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+path, nil))
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
	check("/livez", 204)
	check("/readyz", 204)
	if _, err := p.Exec(t.Context(), "alter table build_run rename to unavailable"); err != nil {
		t.Fatal(err)
	}
	check("/livez", 204)
	check("/readyz", 503)
	if _, err := p.Exec(t.Context(), "alter table unavailable rename to build_run"); err != nil {
		t.Fatal(err)
	}
	check("/readyz", 204)
}
