package projects

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"devops/internal/api"
	"devops/internal/testdb"
)

func accounts(t *testing.T) *pgxpool.Pool {
	t.Helper()
	db := testdb.New(t)
	_, err := db.Exec(t.Context(), `INSERT INTO principal(id,display_name,is_admin,active) VALUES
		(1,'User Admin',true,true),(2,'User Owner',false,true),(3,'User Dev',false,true),(4,'User Disabled',false,false)`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestProjectLifecycle(t *testing.T) {
	db := accounts(t)
	mux := http.NewServeMux()
	Register(mux)
	h := api.Local(db, mux)
	cookies := map[string]*http.Cookie{}
	call := func(want int, actor, method, path, body, match string, key ...string) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("X-Requested-With", "fetch")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", rand.Text())
		if len(key) > 0 {
			r.Header.Set("Idempotency-Key", key[0])
		}
		if match != "" {
			r.Header.Set("If-Match", match)
		}
		if c := cookies[actor]; c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s as %s: expected %d, got %d %s", method, path, actor, want, w.Code, w.Body)
		}
		if path == "/api/dev/login" {
			cookies[actor] = w.Result().Cookies()[0]
		}
		var reply struct{ Data json.RawMessage }
		if want != 204 {
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
				t.Fatal(err)
			}
		}
		return string(reply.Data)
	}
	for _, id := range []string{"1", "2", "3"} {
		call(204, id, "POST", "/api/dev/login", `{"principal_id":"`+id+`"}`, "")
	}
	const projects = "/api/projects"
	const create = `{"slug":"demo","name":"Demo","maintainer_id":"2"}`
	call(403, "2", "GET", "/api/principals?q=user", "", "")
	call(422, "1", "GET", "/api/principals", "", "")
	data := call(200, "1", "GET", "/api/principals?q=user", "", "")
	if strings.Contains(data, "Admin") || strings.Contains(data, "Disabled") || !strings.Contains(data, "Owner") {
		t.Fatal(data)
	}
	call(403, "2", "POST", projects, create, "")
	call(403, "1", "POST", projects, strings.Replace(create, "2", "1", 1), "")
	call(422, "1", "POST", projects, strings.Replace(create, "2", "4", 1), "")
	call(422, "1", "POST", projects, strings.Replace(create, "demo", "-demo", 1), "")
	call(201, "1", "POST", projects, create, "")
	call(409, "1", "POST", projects, create, "")
	if got := call(200, "1", "GET", projects, "", ""); got != `{"items":[],"next_cursor":""}` {
		t.Fatal(got)
	}
	call(404, "1", "GET", projects+"/1", "", "")
	if got := call(200, "2", "GET", projects+"/1", "", ""); !strings.Contains(got, `"roles":["maintainer"]`) {
		t.Fatal(got)
	}
	const members = projects + "/1/members"
	const candidates = projects + "/1/member_candidates?q=user"
	const add = `{"principal_id":"3","roles":["developer","tester"]}`
	const patch = `{"roles":["observer"]}`
	const v1 = `"1"`
	call(404, "1", "GET", members, "", "")
	call(404, "3", "POST", members, add, "")
	call(403, "2", "DELETE", members+"/1", "", v1)
	call(403, "2", "PATCH", members+"/1", patch, v1)
	for _, roles := range []string{`[]`, `["admin"]`, `["developer","developer"]`} {
		call(422, "2", "POST", members, `{"principal_id":"3","roles":`+roles+`}`, "")
	}
	if got := call(201, "2", "POST", members, add, ""); !strings.Contains(got, `"version":"1"`) {
		t.Fatal(got)
	}
	call(409, "2", "POST", members, add, "")
	call(403, "3", "GET", candidates, "", "")
	if got := call(200, "2", "GET", candidates, "", ""); strings.Contains(got, "Dev") || strings.Contains(got, "Owner") || strings.Contains(got, "Disabled") {
		t.Fatal(got)
	}
	call(403, "3", "DELETE", members+"/1", "", v1)
	if _, err := db.Exec(t.Context(), `INSERT INTO project(id,slug,name,created_by) VALUES(99,'other','Other',1);
		INSERT INTO member(id,project_id,principal_id,roles) VALUES(99,99,3,'{maintainer}')`); err != nil {
		t.Fatal(err)
	}
	call(404, "2", "DELETE", members+"/99", "", v1)
	call(404, "2", "PATCH", projects+"/99/members/2", patch, v1)
	call(422, "2", "GET", members+"?limit=101", "", "")
	if got := call(200, "3", "GET", members+"?limit=1", "", ""); !strings.Contains(got, `"next_cursor":"2"`) {
		t.Fatal(got)
	}
	if got := call(200, "3", "GET", members+"?cursor=2", "", ""); !strings.Contains(got, "Owner") || strings.Contains(got, "Dev") {
		t.Fatal(got)
	}
	call(428, "2", "PATCH", members+"/2", patch, "")
	call(422, "2", "PATCH", members+"/2", patch, "*")
	call(422, "2", "PATCH", members+"/2", add, v1)
	call(200, "2", "PATCH", members+"/2", patch, v1)
	call(412, "2", "DELETE", members+"/2", "", v1)
	call(204, "2", "DELETE", members+"/2", "", `"2"`)
	call(404, "3", "GET", members, "", "")
	var epoch int
	if err := db.QueryRow(t.Context(), "SELECT auth_epoch FROM project WHERE id=1").Scan(&epoch); err != nil || epoch != 4 {
		t.Fatalf("epoch=%d err=%v", epoch, err)
	}

	// Replaying a successful write must still require the original actor's current access.
	const grant = `{"principal_id":"3","roles":["maintainer"]}`
	call(201, "2", "POST", members, grant, "", "grant")
	call(201, "2", "POST", members, grant, "", "grant")
	call(409, "2", "POST", members, add, "", "grant")
	call(204, "3", "DELETE", members+"/1", "", v1)
	call(404, "2", "POST", members, grant, "", "grant")
}

// A request started during a revocation must recheck the actor after the lock wait.
func TestConcurrentRevocation(t *testing.T) {
	db := accounts(t)
	ctx := t.Context()
	_, err := db.Exec(ctx, `INSERT INTO project(slug,name,created_by) VALUES('demo','Demo',1);
		INSERT INTO member(project_id,principal_id,roles) VALUES(1,2,'{maintainer}'),(1,3,'{maintainer}')`)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Rollback(ctx)
	other, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback(ctx)
	request := func(memberID string) *http.Request {
		r := httptest.NewRequest("DELETE", "/", nil)
		r.SetPathValue("id", "1")
		r.SetPathValue("member_id", memberID)
		r.Header.Set("If-Match", `"1"`)
		return r.WithContext(ctx)
	}
	if _, err = changeMember(request("2"), owner, api.Actor{ID: 2}); err != nil {
		t.Fatal(err)
	}
	pid := other.Conn().PgConn().PID()
	done := make(chan error, 1)
	go func() { _, err := changeMember(request("1"), other, api.Actor{ID: 3}); done <- err }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var waiting bool
		err = db.QueryRow(ctx, "SELECT cardinality(pg_blocking_pids($1))>0", pid).Scan(&waiting)
		if err != nil || waiting || time.Now().After(deadline) {
			if !waiting {
				t.Errorf("second transaction did not block: %v", err)
			}
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	if err = owner.Commit(ctx); err != nil {
		t.Error(err)
	}
	if err = <-done; err == nil || err.Error() != "not_found" {
		t.Fatalf("revoked actor: %v", err)
	}
}
