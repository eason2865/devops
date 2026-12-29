package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbe(t *testing.T) {
	for _, code := range []int{204, 302, 503} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/livez" {
				w.WriteHeader(204)
				return
			}
			if code == 302 {
				w.Header().Set("Location", "/livez")
			}
			w.WriteHeader(code)
		}))
		if (check(s.URL) == nil) != (code == 204) {
			t.Errorf("unexpected result for status %d", code)
		}
		s.Close()
		if check(s.URL) == nil {
			t.Fatal("stopped server passed")
		}
	}
}
