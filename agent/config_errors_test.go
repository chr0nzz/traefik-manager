package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

var badConfigFiles = map[string]string{
	"broken":        "http:\n  routers: [\n",
	"duplicate_key": "http:\n  routers:\n    d:\n      rule: x\n    d:\n      rule: y\n",
	"services_list": "http:\n  services:\n    - a\n    - b\n",
	"http_scalar":   "http: nope\n",
	"empty":         "",
	"top_list":      "- a\n",
}

func TestAgentSendsEveryConfigFileWhenOneIsBroken(t *testing.T) {
	for kind, content := range badConfigFiles {
		t.Run(kind, func(t *testing.T) {
			a, _, _ := splitConfigApp(t)
			if err := os.WriteFile(filepath.Join(a.cfg.ConfigPath, "bad.yml"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			a.configsReadHandler(rec, httptest.NewRequest(http.MethodGet, "/api/configs", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/configs returned %d: %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Files []fileEntry `json:"files"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, f := range body.Files {
				got[f.Name] = f.Content
			}
			if len(got) != 3 || got["dynamic.yml"] != routeOnlyYAML || got["shared.yml"] != sharedYAML {
				t.Fatalf("good files missing or changed: %v", got)
			}
			if c, ok := got["bad.yml"]; !ok || c != content {
				t.Fatalf("bad.yml must be sent as is so the manager can report it, got %q", c)
			}
		})
	}
}

func TestAgentRouteLookupSkipsABrokenConfigFile(t *testing.T) {
	for kind, content := range badConfigFiles {
		t.Run(kind, func(t *testing.T) {
			a, _, _ := splitConfigApp(t)
			if err := os.WriteFile(filepath.Join(a.cfg.ConfigPath, "bad.yml"), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			body := rawGet(t, a)
			if body["configFile"] != "dynamic.yml" {
				t.Fatalf("route found in %v", body["configFile"])
			}
			if got := originOf(t, body, "http", "middlewares", "chain-no-auth"); got != "shared.yml" {
				t.Fatalf("shared middleware origin = %q", got)
			}
		})
	}
}
