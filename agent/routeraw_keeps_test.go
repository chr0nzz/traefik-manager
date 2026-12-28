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

const twoRoutes = `http:
  routers:
    a:
      rule: Host(` + "`a.example.com`" + `)
      service: s
    b:
      rule: Host(` + "`b.example.com`" + `)
      service: s
      middlewares: [auth]
  services:
    s:
      loadBalancer:
        servers:
          - url: http://10.0.0.1:80
    t:
      loadBalancer:
        servers:
          - url: http://10.0.0.2:80
  middlewares:
    auth:
      basicAuth:
        users: ["a:b"]
tcp:
  routers:
    b:
      rule: HostSNI(` + "`*`" + `)
      service: d
  services:
    d:
      loadBalancer:
        servers:
          - address: 10.0.0.3:5432
`

const routeA = "http:\n  routers:\n    a: {rule: Host(`c.example.com`), service: s}\n"

func keepsApp(t *testing.T, own, other string) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dynamic.yml")
	for name, text := range map[string]string{path: own, filepath.Join(dir, "other.yml"): other} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir()}}, path
}

func rawSaveTo(t *testing.T, a *App, route, content string) (int, map[string]any) {
	t.Helper()
	sent, err := json.Marshal(map[string]any{"content": content})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	a.routeRawSaveHandler(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(sent))), route)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return rec.Code, body
}

func TestRawSaveRefusesWhatItWouldLose(t *testing.T) {
	broken := "http:\n  routers: [\n"
	for _, c := range []struct {
		name, content, other string
		status               int
		code                 string
		params               map[string]any
	}{
		{"name in use", strings.Replace(routeA, " a:", " b:", 1), "", 409, "raw_route_taken", map[string]any{"name": "b", "file": "dynamic.yml"}},
		{"second route in use", routeA + "    b: {rule: Host(`c.example.com`), service: s}\n", "", 409, "raw_route_taken", nil},
		{"name in another file", strings.Replace(routeA, " a:", " far:", 1), strings.Replace(routeA, " a:", " far:", 1), 409, "raw_route_taken", map[string]any{"name": "far", "file": "other.yml"}},
		{"name in another protocol", "tcp:\n  routers:\n    b: {rule: HostSNI(`*`), service: d}\n", "", 409, "raw_route_taken", nil},
		{"new name next to a broken file", strings.Replace(routeA, " a:", " z:", 1), broken, 409, "file_unreadable", nil},
		{"only a comment", "# nothing\n", "", 400, "invalid_yaml", nil},
		{"only text", "just text\n", "", 400, "invalid_yaml", nil},
		{"empty map", "{}\n", "", 400, "router_name_required", nil},
		{"no route", "http:\n  services:\n    s: {loadBalancer: {servers: []}}\n", "", 400, "router_name_required", nil},
		{"other part", routeA + "log:\n  level: DEBUG\n", "", 409, "raw_extra_section", map[string]any{"name": "log", "line": 4.0}},
		{"stores", routeA + "tls:\n  stores:\n    default: {}\n", "", 409, "raw_extra_section", map[string]any{"name": "tls.stores", "line": 5.0}},
		{"routers as a list", "http:\n  routers: [a]\n", "", 409, "raw_text_section", map[string]any{"name": "http.routers", "line": 2.0}},
		{"section as text", "http: x\n", "", 409, "raw_text_section", map[string]any{"name": "http", "line": 1.0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, path := keepsApp(t, twoRoutes, c.other)
			status, body := rawSaveTo(t, a, "dynamic.yml::a", c.content)
			if status != c.status || body["code"] != c.code || body["error"] == "" {
				t.Fatalf("got %d %v", status, body)
			}
			params, _ := body["params"].(map[string]any)
			for k, want := range c.params {
				if params[k] != want {
					t.Errorf("param %s is %v, want %v", k, params[k], want)
				}
			}
			if now, _ := os.ReadFile(path); string(now) != twoRoutes {
				t.Errorf("the file was changed:\n%s", now)
			}
		})
	}
}

func TestRawSaveKeepsWhatOthersUse(t *testing.T) {
	alone := strings.Replace(twoRoutes, "      service: s\n      middlewares: [auth]\n", "      service: t\n", 1)
	toT := strings.Replace(routeA, "service: s", "service: t", 1)
	for _, c := range []struct {
		name, own, other, route, content string
		kept                             bool
	}{
		{"another route", twoRoutes, "", "a", toT, true},
		{"another file", alone, "http:\n  routers:\n    x: {service: s}\n", "a", toT, true},
		{"a pool", alone, "http:\n  services:\n    p: {weighted: {services: [{name: s}]}}\n", "a", toT, true},
		{"a middleware", alone, "http:\n  middlewares:\n    e: {errors: {service: s@file}}\n", "a", toT, true},
		{"the text itself", alone, "", "a", routeA, true},
		{"a file that cannot be read", alone, "http:\n  routers: [\n", "dynamic.yml::a", toT, true},
		{"nobody", alone, "", "a", toT, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, path := keepsApp(t, c.own, c.other)
			if status, body := rawSaveTo(t, a, c.route, c.content); status != http.StatusOK {
				t.Fatalf("got %d %v", status, body)
			}
			doc := readConfigFile(path)
			if _, kept := sectionMap(doc, "http", "services")["s"]; kept != c.kept {
				t.Errorf("service s kept: %v, want %v", kept, c.kept)
			}
			if sectionMap(doc, "http", "routers")["a"] == nil || sectionMap(doc, "tcp", "routers")["b"] == nil {
				t.Errorf("a route is gone: %v", doc)
			}
		})
	}
}

func TestRawSaveKeepsARouteOfAnotherProtocol(t *testing.T) {
	a, path := keepsApp(t, twoRoutes, "")
	content := "http:\n  routers:\n    b: {rule: Host(`new.example.com`), service: s}\n"
	if status, body := rawSaveTo(t, a, "b", content); status != http.StatusOK {
		t.Fatalf("got %d %v", status, body)
	}
	doc := readConfigFile(path)
	if sectionMap(doc, "tcp", "routers")["b"] == nil || sectionMap(doc, "tcp", "services")["d"] == nil {
		t.Errorf("the TCP route is gone: %v", doc["tcp"])
	}
}

func TestRawSaveCanRename(t *testing.T) {
	a, path := keepsApp(t, twoRoutes, "")
	if status, body := rawSaveTo(t, a, "a", strings.Replace(routeA, " a:", " z:", 1)); status != http.StatusOK {
		t.Fatalf("got %d %v", status, body)
	}
	routers := sectionMap(readConfigFile(path), "http", "routers")
	if len(routers) != 2 || routers["z"] == nil || routers["b"] == nil {
		t.Errorf("routers are %v", routers)
	}
}
