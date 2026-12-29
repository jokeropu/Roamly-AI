package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVisitorsGetAPageWhileTheServerStarts(t *testing.T) {
	front := &waking{}
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		front.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if w := get("/trips"); w.Code != 503 || !strings.Contains(w.Body.String(), "waking up") || !strings.Contains(w.Body.String(), `http-equiv="refresh"`) {
		t.Fatalf("a page got %d %s", w.Code, w.Body)
	}
	for path, want := range map[string]int{"/healthz": 200, "/readyz": 503, "/api/trips": 503} {
		if w := get(path); w.Code != want || w.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%s got %d %s", path, w.Code, w.Header())
		}
	}
	front.open(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	if w := get("/trips"); w.Code != 204 {
		t.Fatalf("after the start got %d", w.Code)
	}
}
