package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"devops/internal/api"
	"devops/internal/testdb"
)

func TestRender(t *testing.T) {
	a, err := render()
	if err != nil {
		t.Fatal(err)
	}
	b, err := render()
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("not reproducible: %v", err)
	}
	if verify(a[:len(a)/2], nil) == nil {
		t.Fatal("truncated archive accepted")
	}
	if verify(a, []byte("wrong page")) == nil {
		t.Fatal("unverified page accepted")
	}
}

func setup(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := testdb.New(t)
	_, err := db.Exec(t.Context(), `
        INSERT INTO principal(id,display_name,is_admin) VALUES(1,'dev',false),(2,'observer',false),(3,'admin',true);
        INSERT INTO project(id,slug,name,created_by) VALUES(1,'app','App',3);
        INSERT INTO member(project_id,principal_id,roles) VALUES(1,1,'{developer}'),(1,2,'{observer}');
    `)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

const payload = `{"source_ref":"` + sourceRef + `","template_ref":"` + templateRef + `"}`

func call(t *testing.T, db *pgxpool.Pool, h api.Handler, actor int64, method, body, path string) (any, error) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "http://localhost/api/projects/1/"+path, strings.NewReader(body))
	req.SetPathValue("id", "1")
	var result any
	err := pgx.BeginFunc(t.Context(), db, func(tx pgx.Tx) error {
		var err error
		result, err = h(req, tx, api.Actor{ID: actor, Admin: actor == 3})
		return err
	})
	return result, err
}

func enqueue(t *testing.T, db *pgxpool.Pool) run {
	t.Helper()
	result, err := call(t, db, create, 1, "POST", payload, "runs")
	if err != nil {
		t.Fatal(err)
	}
	r := result.(run)
	if r.Status != "pending" || r.SHA != digest([]byte(source)) || r.Digest != "" {
		t.Fatalf("bad run %+v", r)
	}
	return r
}

func TestProjectRuns(t *testing.T) {
	db := setup(t)
	ctx := t.Context()
	for _, c := range []struct {
		h                  api.Handler
		user               int64
		method, body, code string
	}{
		{create, 2, "POST", payload, "forbidden"},
		{list, 3, "GET", "", "not_found"},
		{create, 1, "POST", strings.Replace(payload, sourceRef, "https://example.invalid", 1), "unsupported_build"},
		{create, 1, "POST", strings.Replace(payload, templateRef, "shell", 1), "unsupported_build"},
		{create, 1, "POST", `{"script":"sh"}`, "invalid_input"},
	} {
		if _, err := call(t, db, c.h, c.user, c.method, c.body, "runs"); err == nil || err.Error() != c.code {
			t.Fatalf("expected %s, got %v", c.code, err)
		}
	}
	if _, err := call(t, db, options, 2, "GET", "", "build_options"); err != nil {
		t.Fatal(err)
	}
	a, b := enqueue(t, db), enqueue(t, db)
	if err := process(ctx, db); err != nil {
		t.Fatal(err)
	}
	var archive []byte
	var hash string
	if err := db.QueryRow(ctx, "SELECT artifact,artifact_digest FROM build_run WHERE status='succeeded' AND id=$1", a.ID).Scan(&archive, &hash); err != nil {
		t.Fatal(err)
	}
	expected, err := render()
	if err != nil || !bytes.Equal(archive, expected) || hash != "sha256:"+digest(archive) {
		t.Fatal("stored artifact verification failed")
	}
	if _, err = db.Exec(ctx, "UPDATE build_run SET artifact_digest='bogus' WHERE id=$1", a.ID); err == nil {
		t.Fatal("bad digest accepted")
	}
	first, err := call(t, db, list, 2, "GET", "", "runs?limit=1")
	if err != nil {
		t.Fatal(err)
	}
	page := first.(map[string]any)
	if page["next_cursor"] != b.ID || page["items"].([]run)[0].ID != b.ID {
		t.Fatalf("wrong first page: %v", first)
	}
	second, err := call(t, db, list, 2, "GET", "", "runs?cursor="+b.ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(second)
	if err != nil || !bytes.Contains(data, []byte(hash)) || !bytes.Contains(data, []byte(templateRef)) {
		t.Fatalf("missing artifact: %s", data)
	}
}

func TestRevokedBeforeDispatch(t *testing.T) {
	db := setup(t)
	enqueue(t, db)
	ctx := t.Context()
	if _, err := db.Exec(ctx, "DELETE FROM member WHERE principal_id=1"); err != nil {
		t.Fatal(err)
	}
	if err := process(ctx, db); err != nil {
		t.Fatal(err)
	}
	var failed bool
	if err := db.QueryRow(ctx, "SELECT status='failed' AND reason<>'' AND artifact IS NULL FROM build_run").Scan(&failed); err != nil || !failed {
		t.Fatalf("revocation: %v", err)
	}
}

func TestLeaseRecovery(t *testing.T) {
	db := setup(t)
	enqueue(t, db)
	ctx := t.Context()
	var wg sync.WaitGroup
	winners := make(chan job, 4)
	for range 4 {
		wg.Go(func() {
			j, err := claim(ctx, db)
			if err == nil {
				winners <- j
			} else if !errors.Is(err, pgx.ErrNoRows) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("claims: %d", len(winners))
	}
	old := <-winners
	if _, err := db.Exec(ctx, "UPDATE build_run SET lease_until=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	current, err := claim(ctx, db)
	if err != nil || current.attempt != 2 {
		t.Fatalf("reclaim: %+v %v", current, err)
	}
	if err := finish(ctx, db, old, nil, "stale"); err != nil {
		t.Fatal(err)
	}
	data, err := render()
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(ctx, db, current, data, ""); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(ctx, "SELECT status FROM build_run").Scan(&status); err != nil || status != "succeeded" {
		t.Fatalf("unexpected status %s: %v", status, err)
	}
}

func TestRunHTTPReplay(t *testing.T) {
	db := setup(t)
	mux := http.NewServeMux()
	Register(mux)
	handler := api.Local(db, mux)
	var cookie *http.Cookie
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), "POST", "http://localhost/api/"+path, strings.NewReader(body))
		req.Header.Set("X-Requested-With", "fetch")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "build-one")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	login := post("dev/login", `{"principal_id":"1"}`)
	if login.Code != 204 || len(login.Result().Cookies()) != 1 {
		t.Fatalf("login %d: %s", login.Code, login.Body)
	}
	cookie = login.Result().Cookies()[0]
	const path = "projects/1/runs"
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			result := post(path, payload)
			if result.Code != 202 || !strings.Contains(result.Body.String(), `"status":"pending"`) {
				t.Errorf("submit %d: %s", result.Code, result.Body)
			}
		})
	}
	wg.Wait()
	var count int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM build_run").Scan(&count); err != nil || count != 1 {
		t.Fatalf("runs: %d, err: %v", count, err)
	}
	if res := post(path, "{}"); res.Code != 409 {
		t.Errorf("conflict %d: %s", res.Code, res.Body)
	}
	if _, err := db.Exec(t.Context(), "DELETE FROM member WHERE principal_id=1"); err != nil {
		t.Fatal(err)
	}
	if res := post(path, payload); res.Code != 404 {
		t.Errorf("replay after removal %d: %s", res.Code, res.Body)
	}
}
