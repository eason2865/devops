package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"devops/internal/testdb"
)

func randomToken() string {
	var key [32]byte
	rand.Read(key[:])
	return hex.EncodeToString(key[:])
}

func TestStagingBoundaries(t *testing.T) {
	duplicate := randomToken()
	invalid := strings.Repeat("z", 64)
	h := Staging(nil, http.NewServeMux(), map[int64]string{1: duplicate, 2: duplicate, 3: "", 4: invalid, 5: randomToken()})
	const login = "/api/auth/login"
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/api/dev/accounts", "", 404},
		{"POST", "/api/dev/login", `{"principal_id":"1"}`, 404},
		{"GET", "/livez", "", 204},
		{"POST", login, `{"principal_id":"1"}`, 422},
		{"POST", login, `{"token":""}`, 401},
		{"POST", login, `{"token":"` + invalid + `"}`, 401},
		{"POST", login, `{"token":"` + duplicate + `"}`, 401},
		{"POST", login, `{"token":"` + randomToken() + `"}`, 401},
	} {
		r := httptest.NewRequest(tc.method, "http://localhost"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("X-Requested-With", "fetch")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want || len(w.Result().Cookies()) != 0 {
			t.Fatalf("%s: expected %d without cookies, received %d", tc.path, tc.want, w.Code)
		}
	}
	for _, r := range []*http.Request{
		httptest.NewRequest("POST", "http://localhost"+login, nil),
		httptest.NewRequest("POST", "http://127.0.0.1"+login, nil),
		httptest.NewRequest("GET", "http://example.com/livez", nil),
	} {
		if r.Host == "127.0.0.1" {
			r.Header.Set("X-Requested-With", "fetch")
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("expected 403, received %d", w.Code)
		}
	}
}

func TestSessionIsolation(t *testing.T) {
	db := testdb.New(t)
	if _, err := db.Exec(t.Context(), `insert into principal(id,display_name,active) values(1,'Demo',true),(2,'Developer',true),(3,'Disabled',false)`); err != nil {
		t.Fatal(err)
	}
	token, disabled := randomToken(), randomToken()
	stage := Staging(db, http.NewServeMux(), map[int64]string{2: token, 3: disabled})
	demo := Local(db, http.NewServeMux())
	call := func(h http.Handler, method, path, body string, c *http.Cookie, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(body))
		r.Header.Set("X-Requested-With", "fetch")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), token) {
			t.Fatalf("%s: unexpected response, status %d, wanted %d", path, w.Code, want)
		}
		if path == "/api/me" && want == 200 && !strings.Contains(w.Body.String(), `"id":"2"`) {
			t.Fatal("wrong account")
		}
		return w.Result()
	}
	call(stage, "GET", "/readyz", "", nil, 204)
	const login = "/api/auth/login"
	body := `{"token":"` + token + `"}`
	call(stage, "POST", login, `{"token":"`+disabled+`"}`, nil, 403)
	c := call(stage, "POST", login, body, nil, 204).Cookies()[0]
	d := call(demo, "POST", "/api/dev/login", `{"principal_id":"1"}`, nil, 204).Cookies()[0]
	if c.Name == d.Name || c.Value == token || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/api" {
		t.Fatal("invalid staging cookie")
	}
	call(stage, "GET", "/api/me", "", d, 401)
	call(demo, "GET", "/api/me", "", c, 401)
	call(stage, "GET", "/api/me", "", &http.Cookie{Name: c.Name, Value: d.Value}, 401)
	call(stage, "GET", "/api/me", "", c, 200)
	next := call(stage, "POST", login, body, c, 204).Cookies()[0]
	call(stage, "GET", "/api/me", "", c, 401)
	call(stage, "GET", "/api/me", "", next, 200)
	call(stage, "POST", "/api/auth/logout", "", next, 204)
	call(stage, "GET", "/api/me", "", next, 401)
}
