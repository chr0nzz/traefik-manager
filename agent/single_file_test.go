package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const singleRoutes = "http:\n  routers:\n    keep:\n      rule: Host(`keep.example.com`)\n      service: keep\n  services:\n    keep:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n"

func singleFileApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "routes.yml")
	writeFile(t, path, singleRoutes)
	return &App{cfg: &Config{ConfigPath: path, BackupDir: filepath.Join(root, "state")}}
}

func postConfig(a *App, name, content string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"name": name, "content": content})
	rec := httptest.NewRecorder()
	a.configsWriteHandler(rec, httptest.NewRequest(http.MethodPost, "/api/configs", bytes.NewReader(body)))
	return rec
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body struct {
		Code   string         `json:"code"`
		Params map[string]any `json:"params"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != status || body.Code != code {
		t.Fatalf("want %d %s, got %d %s", status, code, rec.Code, rec.Body.String())
	}
	if code == "single_config_file" && body.Params["file"] != "routes.yml" {
		t.Fatalf("params %v", body.Params)
	}
}

func unchangedSingle(t *testing.T, a *App) {
	t.Helper()
	got, err := os.ReadFile(a.cfg.ConfigPath)
	if err != nil || string(got) != singleRoutes {
		t.Fatalf("the config file changed: %v\n%s", err, got)
	}
	entries, _ := os.ReadDir(filepath.Dir(a.cfg.ConfigPath))
	for _, e := range entries {
		if e.Name() != "routes.yml" && e.Name() != "state" {
			t.Fatalf("%s was created", e.Name())
		}
	}
}

func TestSingleFileWriteAcceptsOnlyItsOwnName(t *testing.T) {
	a := singleFileApp(t)
	for _, name := range []string{"dynamic.yml", "new.yml", "", "ROUTES.yml", "../routes.yml", "/etc/routes.yml", "routes.yml/", "routes.yml\x00", "%72outes.yml"} {
		wantCode(t, postConfig(a, name, "http: {}\n"), http.StatusConflict, "single_config_file")
		unchangedSingle(t, a)
	}
	if _, err := os.Stat(a.backupDir()); err == nil {
		t.Fatal("a refused write took a backup")
	}
	if rec := postConfig(a, "routes.yml", "http: {}\n"); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := readTrim(t, a.cfg.ConfigPath); got != "http: {}" {
		t.Fatalf("the file holds %q", got)
	}
}

func TestMissingConfigPathOnlyTakesItsOwnName(t *testing.T) {
	a := singleFileApp(t)
	os.Remove(a.cfg.ConfigPath)
	wantCode(t, postConfig(a, "other.yml", "http: {}\n"), http.StatusNotFound, "config_path_not_found")
	if _, err := os.Stat(a.cfg.ConfigPath); err == nil {
		t.Fatal("a refused write created the file")
	}
	if rec := postConfig(a, "routes.yml", "http: {}\n"); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
}

func TestFolderAgentStillTakesNewFiles(t *testing.T) {
	a := singleFileApp(t)
	a.cfg.ConfigPath = filepath.Dir(a.cfg.ConfigPath)
	if rec := postConfig(a, "new.yml", "http: {}\n"); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := readTrim(t, filepath.Join(a.cfg.ConfigPath, "new.yml")); got != "http: {}" {
		t.Fatalf("new.yml holds %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(a.cfg.ConfigPath, "routes.yml")); string(got) != singleRoutes {
		t.Fatal("routes.yml changed")
	}
}

func TestSingleFileBackupRestoreAcceptsOnlyItsOwnBackups(t *testing.T) {
	a := singleFileApp(t)
	if err := os.MkdirAll(a.backupDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	restore := func(base string) *httptest.ResponseRecorder {
		name := base + ".20260101_010101.bak"
		writeFile(t, filepath.Join(a.backupDir(), name), "http: {}\n")
		rec := httptest.NewRecorder()
		a.restoreHandler(rec, httptest.NewRequest(http.MethodPost, "/api/restore/"+name, nil))
		return rec
	}
	wantCode(t, restore("other.yml"), http.StatusBadRequest, "no_config_match")
	unchangedSingle(t, a)
	if rec := restore("routes.yml"); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := readTrim(t, a.cfg.ConfigPath); got != "http: {}" {
		t.Fatalf("the file holds %q", got)
	}
}

func TestSingleFileRawRouteUsesTheRealFile(t *testing.T) {
	a := singleFileApp(t)
	get := func(id string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		a.routeRawGetHandler(rec, httptest.NewRequest(http.MethodGet, "/", nil), id)
		return rec
	}
	save := func(id, content string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"content": content})
		rec := httptest.NewRecorder()
		a.routeRawSaveHandler(rec, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)), id)
		return rec
	}
	edited := strings.Replace(singleRoutes, "keep.example.com", "moved.example.com", 1)
	wantCode(t, get("other.yml::keep"), http.StatusConflict, "single_config_file")
	wantCode(t, save("other.yml::keep", edited), http.StatusConflict, "single_config_file")
	unchangedSingle(t, a)
	if rec := get("routes.yml::keep"); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if rec := save("routes.yml::keep", edited); rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
	if got := readTrim(t, a.cfg.ConfigPath); !strings.Contains(got, "moved.example.com") {
		t.Fatalf("the edit is missing:\n%s", got)
	}
}

func TestRawRouteSaveRefusesAFileItCannotRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	a := singleFileApp(t)
	if err := os.Chmod(a.cfg.ConfigPath, 0); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"content": "http:\n  routers:\n    x:\n      rule: Host(`x.example.com`)\n      service: api@internal\n"})
	rec := httptest.NewRecorder()
	a.routeRawSaveHandler(rec, httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(body)), "routes.yml::x")
	wantCode(t, rec, http.StatusInternalServerError, "config_file_unreadable")
	if err := os.Chmod(a.cfg.ConfigPath, 0o644); err != nil {
		t.Fatal(err)
	}
	unchangedSingle(t, a)
}
