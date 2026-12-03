package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func restartFrom(a *App, addr string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/static/restart", nil)
	req.RemoteAddr = addr
	rec := httptest.NewRecorder()
	a.staticRestartHandler(rec, req)
	return rec
}

func pillApp(t *testing.T, limit int) (*App, *time.Time) {
	t.Helper()
	now := time.Now()
	a := &App{cfg: &Config{RestartMethod: "poison-pill", SignalFilePath: filepath.Join(t.TempDir(), "restart.sig"), RestartLimit: limit}}
	a.restarts.now = func() time.Time { return now }
	return a, &now
}

func TestRestartBurstIsLimitedPerCaller(t *testing.T) {
	a, _ := pillApp(t, 3)
	var codes []int
	for i := 0; i < 4; i++ {
		codes = append(codes, restartFrom(a, "10.0.0.1:5000").Code)
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 200 || codes[3] != http.StatusTooManyRequests {
		t.Fatalf("want 200 x3 then 429, got %v", codes)
	}
	if got := restartFrom(a, "10.0.0.2:5000").Code; got != 200 {
		t.Fatalf("another caller must not be limited, got %d", got)
	}
}

func TestRestartLimitSaysWhenToRetry(t *testing.T) {
	a, now := pillApp(t, 3)
	for i := 0; i < 3; i++ {
		restartFrom(a, "10.0.0.1:5000")
		*now = now.Add(10 * time.Second)
	}
	rec := restartFrom(a, "10.0.0.1:5000")
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	params, _ := body["params"].(map[string]any)
	if rec.Code != http.StatusTooManyRequests || body["code"] != "restart_rate_limited" {
		t.Fatalf("got %d %v", rec.Code, body)
	}
	if params["seconds"] != float64(30) || rec.Header().Get("Retry-After") != strconv.Itoa(30) {
		t.Fatalf("want a 30 s wait, got %v and Retry-After %q", params, rec.Header().Get("Retry-After"))
	}
	*now = now.Add(30 * time.Second)
	if got := restartFrom(a, "10.0.0.1:5000").Code; got != 200 {
		t.Fatalf("restart must be allowed after the wait, got %d", got)
	}
}

func TestFailedRestartsDoNotCount(t *testing.T) {
	a, _ := pillApp(t, 3)
	a.cfg.SignalFilePath = filepath.Join(t.TempDir(), "missing", "restart.sig")
	for i := 0; i < 6; i++ {
		if got := restartFrom(a, "10.0.0.1:5000").Code; got == http.StatusTooManyRequests {
			t.Fatal("failed restarts must not use up the limit")
		}
	}
}

func TestRestartLimitZeroDisables(t *testing.T) {
	a, _ := pillApp(t, 0)
	for i := 0; i < 10; i++ {
		if got := restartFrom(a, "10.0.0.1:5000").Code; got != 200 {
			t.Fatalf("limit 0 must not refuse, got %d", got)
		}
	}
}

func TestRestartLimitDefault(t *testing.T) {
	t.Setenv("TMA_API_KEY", "k")
	if got := loadConfig().RestartLimit; got != 3 {
		t.Fatalf("default restart limit %d", got)
	}
}
