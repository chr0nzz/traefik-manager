package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const staticWithPlugin = "experimental:\n  plugins:\n    sablier:\n      moduleName: github.com/acouvreur/sablier\n      version: v1.8.0\n"

func staticApp(t *testing.T, dynamic string) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "dynamic")
	os.MkdirAll(cfgDir, 0o755)
	if dynamic != "" {
		os.WriteFile(filepath.Join(cfgDir, "mw.yml"), []byte(dynamic), 0o644)
	}
	static := filepath.Join(dir, "traefik.yml")
	os.WriteFile(static, []byte(staticWithPlugin), 0o644)
	return &App{cfg: &Config{StaticConfigPath: static, ConfigPath: cfgDir, BackupDir: filepath.Join(dir, "bak")}}, static
}

func saveStatic(a *App, content string) *httptest.ResponseRecorder {
	b, _ := json.Marshal(map[string]string{"content": content})
	rec := httptest.NewRecorder()
	a.staticWriteHandler(rec, httptest.NewRequest(http.MethodPost, "/api/static", strings.NewReader(string(b))))
	return rec
}

func TestStaticSaveRefusesInvalidYAML(t *testing.T) {
	a, static := staticApp(t, "")
	for _, content := range []string{"entryPoints: [unclosed", "   \n"} {
		rec := saveStatic(a, content)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%q: want 400, got %d: %s", content, rec.Code, rec.Body.String())
		}
	}
	if got, _ := os.ReadFile(static); string(got) != staticWithPlugin {
		t.Fatalf("static config was overwritten: %q", got)
	}
}

func TestStaticSaveRefusesRemovingPluginInUse(t *testing.T) {
	a, static := staticApp(t, "http:\n  middlewares:\n    wake:\n      plugin:\n        sablier:\n          group: demo\n")
	rec := saveStatic(a, "entryPoints:\n  web:\n    address: ':80'\n")
	if rec.Code != http.StatusConflict {
		t.Fatalf("want 409, got %d: %s", rec.Code, rec.Body.String())
	}
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	users, _ := body["inUseBy"].([]any)
	if len(users) != 1 || users[0] != "wake" || body["code"] != "plugin_in_use" {
		t.Fatalf("unexpected body %v", body)
	}
	if got, _ := os.ReadFile(static); string(got) != staticWithPlugin {
		t.Fatal("static config was overwritten")
	}
}

func TestStaticSaveAllowsRemovingUnusedPlugin(t *testing.T) {
	a, static := staticApp(t, "http:\n  middlewares:\n    other:\n      headers: {}\n")
	content := "entryPoints:\n  web:\n    address: ':80'\n"
	rec := saveStatic(a, content)
	if rec.Code != http.StatusOK {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got, _ := os.ReadFile(static); string(got) != content {
		t.Fatal("static config not written")
	}
}
