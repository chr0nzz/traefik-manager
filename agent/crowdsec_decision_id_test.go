package main

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestADecisionDeleteOnlyForwardsNumericIDs(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.EscapedPath())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"nbDeleted":"1"}`))
	}))
	defer srv.Close()
	app := &App{cfg: &Config{CrowdSecLAPIURL: srv.URL, CrowdSecAPIKey: "k", CrowdSecReadTimeout: 5}}

	refused := []string{
		"/api/crowdsec/decisions/abc",
		"/api/crowdsec/decisions/1/../../v1/alerts",
		"/api/crowdsec/decisions/..%2Fv1%2Falerts",
		"/api/crowdsec/decisions/0",
		"/api/crowdsec/decisions/-1",
		"/api/crowdsec/decisions/12a",
		"/api/crowdsec/decisions/",
		"/api/crowdsec/decisions/99999999999999999999",
	}
	for _, path := range refused {
		rec := httptest.NewRecorder()
		app.router(rec, httptest.NewRequest(http.MethodDelete, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d", path, rec.Code)
		}
	}
	mu.Lock()
	if len(seen) != 0 {
		t.Fatalf("refused ids must not reach the LAPI, got %v", seen)
	}
	mu.Unlock()

	rec := httptest.NewRecorder()
	app.router(rec, httptest.NewRequest(http.MethodDelete, "/api/crowdsec/decisions/42", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("a numeric id should be forwarded, got %d %s", rec.Code, rec.Body.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || seen[0] != "DELETE /v1/decisions/42" {
		t.Fatalf("want one DELETE /v1/decisions/42, got %v", seen)
	}
}
