package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigWriteOnlyAcceptsYAMLNames(t *testing.T) {
	dir := t.TempDir()
	a := &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir()}}
	for _, name := range []string{"evil.sh", "x.json", "authorized_keys", "a.yml.bak", "noext"} {
		rec := httptest.NewRecorder()
		body := `{"name":"` + name + `","content":"http: {}"}`
		a.configsWriteHandler(rec, httptest.NewRequest(http.MethodPost, "/api/configs", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: want 400, got %d: %s", name, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Fatalf("%s was written", name)
		}
	}
	for _, name := range []string{"a.yml", "b.yaml"} {
		rec := httptest.NewRecorder()
		body := `{"name":"` + name + `","content":"http: {}"}`
		a.configsWriteHandler(rec, httptest.NewRequest(http.MethodPost, "/api/configs", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: want 200, got %d: %s", name, rec.Code, rec.Body.String())
		}
	}
}

func TestBodyLimitRefusesLargeRequests(t *testing.T) {
	dir := t.TempDir()
	a := &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir(), MaxBodyBytes: 1 << 20}}
	h := a.bodyLimitMiddleware(http.HandlerFunc(a.router))
	big := `{"name":"a.yml","content":"` + strings.Repeat("x", 2<<20) + `"}`

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/configs", strings.NewReader(big)))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("declared length: want 413, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/configs", bytes.NewReader([]byte(big)))
	req.ContentLength = -1
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("chunked body over the limit was accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "a.yml")); err == nil {
		t.Fatal("oversized body was written")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/configs", strings.NewReader(`{"name":"a.yml","content":"http: {}"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("small body: want 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMaxBodyDefault(t *testing.T) {
	t.Setenv("TMA_API_KEY", "k")
	t.Setenv("TMA_MAX_BODY_MB", "")
	if got := loadConfig().MaxBodyBytes; got != 10<<20 {
		t.Fatalf("default limit %d", got)
	}
	t.Setenv("TMA_MAX_BODY_MB", "50")
	if got := loadConfig().MaxBodyBytes; got != 50<<20 {
		t.Fatalf("configured limit %d", got)
	}
}
