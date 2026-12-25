package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const longMainKey = "a-main-key-with-over-twenty-letters"

func limitedApp(t *testing.T, mainKey string, limit int) (http.Handler, func(string) int) {
	a := &App{cfg: &Config{APIKey: mainKey, RateLimit: limit}, keys: newKeyStore(t.TempDir()), wrongKeys: newLimiterStore(wrongKeyLimit(limit))}
	h := a.apiHandler()
	return h, func(key string) int {
		req := httptest.NewRequest("GET", "/api/keys", nil)
		req.Header.Set("X-Api-Key", key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
}

func TestWrongKeysHaveTheirOwnLimit(t *testing.T) {
	_, call := limitedApp(t, longMainKey, 5)
	for i := 0; i < 5; i++ {
		if got := call("wrong"); got != http.StatusUnauthorized {
			t.Fatalf("wrong key %d: %d", i, got)
		}
	}
	if got := call("wrong"); got != http.StatusTooManyRequests {
		t.Fatalf("wrong key over the limit: %d", got)
	}
	for i := 0; i < 5; i++ {
		if got := call(longMainKey); got != http.StatusOK {
			t.Fatalf("right key %d: %d", i, got)
		}
	}
	if got := call(longMainKey); got != http.StatusTooManyRequests {
		t.Fatalf("right key over the limit: %d", got)
	}
}

func TestWrongKeysAreLimitedWithoutAGeneralLimit(t *testing.T) {
	_, call := limitedApp(t, longMainKey, 0)
	for i := 0; i < 300; i++ {
		call("wrong")
	}
	if got := call("wrong"); got != http.StatusTooManyRequests {
		t.Fatalf("wrong key: %d", got)
	}
	for i := 0; i < 400; i++ {
		if got := call(longMainKey); got != http.StatusOK {
			t.Fatalf("right key: %d", got)
		}
	}
}

func TestAShortMainKeyWaitsAfterWrongKeys(t *testing.T) {
	_, call := limitedApp(t, "short", 5)
	for i := 0; i < 5; i++ {
		call("wrong")
	}
	if got := call("short"); got != http.StatusTooManyRequests {
		t.Fatalf("short key: %d", got)
	}
}

func TestTheSignalFileIsARegularFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	os.WriteFile(target, []byte("kept"), 0o600)
	path := filepath.Join(dir, "restart.sig")
	a := &App{cfg: &Config{RestartMethod: "poison-pill", SignalFilePath: path}}
	send := func() int {
		rec := httptest.NewRecorder()
		a.staticRestartHandler(rec, httptest.NewRequest("POST", "/api/static/restart", strings.NewReader("")))
		return rec.Code
	}
	for name, make := range map[string]func() error{
		"link": func() error { return os.Symlink(target, path) },
		"pipe": func() error { return syscall.Mkfifo(path, 0o600) },
	} {
		if err := make(); err != nil {
			t.Fatal(err)
		}
		if got := send(); got != http.StatusInternalServerError {
			t.Fatalf("%s: %d", name, got)
		}
		if a.restartAfterCertChange(httptest.NewRequest("POST", "/", nil)) {
			t.Fatalf("%s: written after a certificate change", name)
		}
		os.Remove(path)
	}
	if got, _ := os.ReadFile(target); string(got) != "kept" {
		t.Fatalf("target: %q", got)
	}
	if got := send(); got != http.StatusOK {
		t.Fatalf("file: %d", got)
	}
	if got, _ := os.ReadFile(path); string(got) != "restart" {
		t.Fatalf("file: %q", got)
	}
}
