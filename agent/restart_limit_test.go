package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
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

func TestRestartTotalCapCoversEveryCaller(t *testing.T) {
	a, _ := pillApp(t, 3)
	a.cfg.RestartTotalLimit = 4
	for i := 0; i < 4; i++ {
		if got := restartFrom(a, "10.0.1."+strconv.Itoa(i)+":5000").Code; got != 200 {
			t.Fatalf("restart %d refused with %d", i, got)
		}
	}
	if got := restartFrom(a, "10.0.1.99:5000").Code; got != http.StatusTooManyRequests {
		t.Fatalf("a fresh address must not get past the total cap, got %d", got)
	}
}

func TestSimultaneousRestartsStayWithinLimit(t *testing.T) {
	a, _ := pillApp(t, 3)
	a.cfg.RestartTotalLimit = 3
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if restartFrom(a, "10.0.2."+strconv.Itoa(i%2)+":5000").Code == 200 {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if ok != 3 {
		t.Fatalf("want exactly 3 restarts, got %d", ok)
	}
}

func TestFailedRestartFreesItsSlot(t *testing.T) {
	a, _ := pillApp(t, 1)
	good := a.cfg.SignalFilePath
	a.cfg.SignalFilePath = filepath.Join(t.TempDir(), "missing", "restart.sig")
	if got := restartFrom(a, "10.0.0.1:5000").Code; got != http.StatusInternalServerError {
		t.Fatalf("want a failed restart, got %d", got)
	}
	a.cfg.SignalFilePath = good
	if got := restartFrom(a, "10.0.0.1:5000").Code; got != 200 {
		t.Fatalf("a failed restart used up the limit, got %d", got)
	}
}

func TestCertRemovalUsesTheRestartLimit(t *testing.T) {
	dir := t.TempDir()
	store := filepath.Join(dir, "acme.json")
	writeStore(t, store, "a.example.com", "b.example.com", "c.example.com")
	a := deleteApp(dir, store)
	a.cfg.RestartLimit = 2
	for i := 0; i < 3; i++ {
		if got := postDelete(a, "missing.example.com").Code; got != http.StatusNotFound {
			t.Fatalf("want 404, got %d", got)
		}
	}
	for _, d := range []string{"a.example.com", "b.example.com"} {
		if w := postDelete(a, d); w.Code != 200 {
			t.Fatalf("removal refused: %d %s", w.Code, w.Body.String())
		}
	}
	w := postDelete(a, "c.example.com")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", w.Code)
	}
	if got := storeDomains(t, store); len(got) != 1 || got[0] != "c.example.com" {
		t.Fatalf("a refused removal changed the store: %v", got)
	}
}

func TestCertRestoreUsesTheRestartLimit(t *testing.T) {
	a, root := restoreApp(t, "poison-pill", "acme.json")
	a.cfg.RestartLimit = 1
	writeBak(t, a, "acme.json.20260914_101010.bak", restoredStore)
	if w := postRestore(a, "acme.json.20260914_101010.bak"); w.Code != 200 {
		t.Fatalf("restore refused: %d %s", w.Code, w.Body.String())
	}
	store := filepath.Join(root, "acme.json")
	writeStore(t, store, "live.example.com")
	if w := postRestore(a, "acme.json.20260914_101010.bak"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", w.Code)
	}
	if got := storeDomains(t, store); len(got) != 1 || got[0] != "live.example.com" {
		t.Fatalf("a refused restore changed the store: %v", got)
	}
}

func TestRestartTotalLimitDefault(t *testing.T) {
	t.Setenv("TMA_API_KEY", "k")
	if got := loadConfig().RestartTotalLimit; got != 10 {
		t.Fatalf("default total restart limit %d", got)
	}
}

func TestRestartLimitOffWords(t *testing.T) {
	t.Setenv("TMA_API_KEY", "k")
	for _, word := range []string{"off", "OFF", "false", "none", " off ", "0"} {
		t.Setenv("TMA_RESTART_LIMIT", word)
		t.Setenv("TMA_RESTART_TOTAL_LIMIT", word)
		cfg := loadConfig()
		if cfg.RestartLimit != 0 || cfg.RestartTotalLimit != 0 {
			t.Fatalf("%q must disable the limits, got %d and %d", word, cfg.RestartLimit, cfg.RestartTotalLimit)
		}
	}
	t.Setenv("TMA_RESTART_LIMIT", "5")
	t.Setenv("TMA_RESTART_TOTAL_LIMIT", "junk")
	cfg := loadConfig()
	if cfg.RestartLimit != 5 || cfg.RestartTotalLimit != 10 {
		t.Fatalf("got %d and %d", cfg.RestartLimit, cfg.RestartTotalLimit)
	}
}

func TestGiveBackAfterTheWindowAddsNoSlot(t *testing.T) {
	a, now := pillApp(t, 3)
	a.cfg.RestartTotalLimit = 3
	slot, wait := a.restarts.take("10.0.3.1", 3, 3)
	if slot == nil || wait != 0 {
		t.Fatal("first slot refused")
	}
	*now = now.Add(restartWindow + time.Second)
	var codes []int
	for i := 0; i < 2; i++ {
		codes = append(codes, restartFrom(a, "10.0.3.1:5000").Code)
	}
	slot.settle(false)
	for i := 0; i < 2; i++ {
		codes = append(codes, restartFrom(a, "10.0.3.1:5000").Code)
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 200 || codes[3] != http.StatusTooManyRequests {
		t.Fatalf("want 200 x3 then 429, got %v", codes)
	}
}

func TestRefusedCallerDoesNotUseUpTheTotal(t *testing.T) {
	a, _ := pillApp(t, 2)
	a.cfg.RestartTotalLimit = 4
	for i := 0; i < 2; i++ {
		restartFrom(a, "10.0.4.1:5000")
	}
	for i := 0; i < 5; i++ {
		if got := restartFrom(a, "10.0.4.1:5000").Code; got != http.StatusTooManyRequests {
			t.Fatalf("want 429, got %d", got)
		}
	}
	for i := 0; i < 2; i++ {
		if got := restartFrom(a, "10.0.4.2:5000").Code; got != 200 {
			t.Fatalf("another caller was refused after a refused caller, got %d", got)
		}
	}
}
