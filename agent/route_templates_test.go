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

const templatedRouteYAML = `http:
  routers:
    plex-rtr:
      rule: {{ env "PLEX_RULE" }}
      service: plex-svc
    {{ env "EXTRA" }}-rtr:
      rule: 'Host(` + "`{{ .Host }}`" + `)'
      service: plex-svc
  services:
    plex-svc:
      loadBalancer:
        servers:
          - url: {{ env "PLEX_URL" }}
`

const templatedSharedYAML = `http:
  middlewares:
    sec-headers:
      headers:
        customRequestHeaders:
          X-Host: {{ env "HOST" }}
  serversTransports:
    plex-transport:
      forwardingTimeouts:
        dialTimeout: 30s
`

func templatedApp(t *testing.T, route, shared string) (*App, string, string) {
	t.Helper()
	dir := t.TempDir()
	own := filepath.Join(dir, "dynamic.yml")
	other := filepath.Join(dir, "shared.yml")
	if err := os.WriteFile(own, []byte(route), 0o644); err != nil {
		t.Fatal(err)
	}
	if shared != "" {
		if err := os.WriteFile(other, []byte(shared), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir()}}, own, other
}

func rawSaveID(t *testing.T, a *App, id string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/routes/"+id+"/raw", strings.NewReader(string(encoded)))
	rec := httptest.NewRecorder()
	a.routeRawSaveHandler(rec, req, id)
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func TestAgentRawRouteShowsTemplatedFile(t *testing.T) {
	a, _, _ := templatedApp(t, templatedRouteYAML, "")
	raw, _ := rawGet(t, a)["raw"].(string)
	for _, want := range []string{`{{ env "PLEX_RULE" }}`, `{{ env "PLEX_URL" }}`} {
		if !strings.Contains(raw, want) {
			t.Errorf("raw YAML is missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "__TM_TPL_") {
		t.Errorf("raw YAML leaks a placeholder:\n%s", raw)
	}
}

func TestAgentRawSaveKeepsTemplates(t *testing.T) {
	a, own, _ := templatedApp(t, templatedRouteYAML, "")
	raw := rawGet(t, a)["raw"].(string)
	code, body := rawSave(t, a, map[string]any{"content": raw})
	if code != http.StatusOK {
		t.Fatalf("save returned %d: %v", code, body)
	}
	after, _ := os.ReadFile(own)
	text := string(after)
	for _, want := range []string{
		`rule: {{ env "PLEX_RULE" }}`,
		`{{ env "EXTRA" }}-rtr:`,
		"Host(`{{ .Host }}`)",
		`url: {{ env "PLEX_URL" }}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("saved file lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "__TM_TPL_") {
		t.Errorf("saved file holds a placeholder:\n%s", text)
	}
}

func TestAgentRawSaveRefusesUnreadableTargetFile(t *testing.T) {
	broken := "http:\n  routers: [\n"
	a, own, _ := templatedApp(t, broken, "")
	content := "http:\n  routers:\n    plex-rtr:\n      rule: Host(`a`)\n      service: plex-svc\n" +
		"  services:\n    plex-svc:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n"
	code, _ := rawSaveID(t, a, "dynamic.yml::plex-rtr", map[string]any{"content": content})
	if code == http.StatusOK {
		t.Fatalf("save of a route into an unreadable file returned 200")
	}
	after, _ := os.ReadFile(own)
	if string(after) != broken {
		t.Errorf("unreadable file was rewritten:\n%s", after)
	}
}

func TestAgentSharedDefinitionWriteKeepsTemplates(t *testing.T) {
	route := `http:
  routers:
    plex-rtr:
      rule: Host(` + "`plex.example.com`" + `)
      service: plex-svc
  services:
    plex-svc:
      loadBalancer:
        servers:
          - url: http://10.0.0.5:32400
        serversTransport: plex-transport
`
	a, _, shared := templatedApp(t, route, templatedSharedYAML)
	raw := strings.Replace(rawGet(t, a)["raw"].(string), "30s", "99s", 1)
	code, body := rawSave(t, a, map[string]any{"content": raw, "applyShared": true})
	if code != http.StatusOK {
		t.Fatalf("save returned %d: %v", code, body)
	}
	after, _ := os.ReadFile(shared)
	text := string(after)
	if !strings.Contains(text, "99s") {
		t.Fatalf("shared change was not written:\n%s", text)
	}
	if !strings.Contains(text, `X-Host: {{ env "HOST" }}`) || strings.Contains(text, "__TM_TPL_") {
		t.Errorf("shared file template changed:\n%s", text)
	}
}

func TestAgentSharedDefinitionWriteRefusesUnreadableFile(t *testing.T) {
	a, _, shared := templatedApp(t, "", "")
	broken := "http:\n  middlewares: [\n"
	if err := os.WriteFile(shared, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	err := a.writeSharedDefinitions([]sharedChange{{
		Path: shared, File: "shared.yml",
		Dep:   routeDep{"http", "middlewares", "sec-headers"},
		Value: map[string]any{"headers": map[string]any{}},
	}})
	if err == nil {
		t.Fatal("writing into an unreadable file did not fail")
	}
	after, _ := os.ReadFile(shared)
	if string(after) != broken {
		t.Errorf("unreadable file was rewritten:\n%s", after)
	}
}

func TestTemplatePlaceholdersRoundTrip(t *testing.T) {
	for _, in := range []string{
		`rule: {{ env "X" }}`,
		"literal __TM_TPL_41__ text",
		"__TM_TPL_zz__ and __TM_TPL_4__",
		"{{ \"\u00e9\" }} x",
	} {
		if got := string(showTemplates(hideTemplates([]byte(in)))); got != in {
			t.Errorf("round trip of %q gave %q", in, got)
		}
	}
	if strings.Contains(string(hideTemplates([]byte(`a: {{ x }}`))), "{{") {
		t.Error("template was not hidden")
	}
}

func TestAgentSharedDefinitionWriteChangesNothingWhenALaterFileIsUnreadable(t *testing.T) {
	a, _, first := templatedApp(t, "", templatedSharedYAML)
	later := filepath.Join(filepath.Dir(first), "uv-later.yml")
	broken := "http:\n  middlewares: [\n"
	if err := os.WriteFile(later, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	err := a.writeSharedDefinitions([]sharedChange{
		{Path: first, File: "shared.yml", Dep: routeDep{"http", "middlewares", "sec-headers"},
			Value: map[string]any{"headers": map[string]any{}}},
		{Path: later, File: "uv-later.yml", Dep: routeDep{"http", "middlewares", "other"},
			Value: map[string]any{"headers": map[string]any{}}},
	})
	if err == nil {
		t.Fatal("writing into an unreadable file did not fail")
	}
	if after, _ := os.ReadFile(first); string(after) != templatedSharedYAML {
		t.Errorf("earlier file was rewritten:\n%s", after)
	}
	if after, _ := os.ReadFile(later); string(after) != broken {
		t.Errorf("unreadable file was rewritten:\n%s", after)
	}
	if entries, _ := os.ReadDir(a.cfg.BackupDir); len(entries) != 0 {
		t.Errorf("backups were made: %d", len(entries))
	}
}

func TestAgentRawSaveWithPlaceholderTextAddsNoRouter(t *testing.T) {
	a, own, _ := templatedApp(t, templatedRouteYAML, "")
	forged := forgedPlaceholder("x`)'\n    evil-rtr:\n      rule: Host(`evil`)\n      service: plex-svc\n    tail:\n      rule: 'Host(`y")
	raw := strings.Replace(rawGet(t, a)["raw"].(string), `rule: {{ env "PLEX_RULE" }}`, "rule: 'Host(`"+forged+"`)'", 1)
	code, body := rawSave(t, a, map[string]any{"content": raw})
	if code != http.StatusOK {
		t.Fatalf("save returned %d: %v", code, body)
	}
	after, _ := os.ReadFile(own)
	if strings.Contains(string(after), "evil-rtr") && !strings.Contains(string(after), forged) {
		t.Fatalf("placeholder text was decoded into the file:\n%s", after)
	}
	var cfg map[string]any
	if err := unmarshalConfig(after, &cfg); err != nil {
		t.Fatal(err)
	}
	routers := cfg["http"].(map[string]any)["routers"].(map[string]any)
	if _, ok := routers["evil-rtr"]; ok || len(routers) != 2 {
		t.Fatalf("routers changed: %v\n%s", routers, after)
	}
	if !strings.Contains(string(after), forged) {
		t.Errorf("placeholder text was not kept:\n%s", after)
	}
}

func TestAgentMergeWritesRefuseEveryUnreadableFile(t *testing.T) {
	content := "http:\n  routers:\n    plex-rtr:\n      rule: Host(`a`)\n      service: plex-svc\n" +
		"  services:\n    plex-svc:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.5:80\n"
	for name, bad := range map[string]string{
		"list":      "- http:\n    routers: {}\n",
		"scalar":    "keep everything here\n",
		"duplicate": "http:\n  routers:\n    keep:\n      service: s\n    keep:\n      service: t\n",
	} {
		a, own, shared := templatedApp(t, bad, bad)
		if code, _ := rawSaveID(t, a, "dynamic.yml::plex-rtr", map[string]any{"content": content}); code == http.StatusOK {
			t.Errorf("%s: raw save into the file returned 200", name)
		}
		err := a.writeSharedDefinitions([]sharedChange{{Path: shared, File: "shared.yml",
			Dep: routeDep{"http", "middlewares", "m"}, Value: map[string]any{}}})
		if err == nil {
			t.Errorf("%s: shared write did not fail", name)
		}
		for _, p := range []string{own, shared} {
			if after, _ := os.ReadFile(p); string(after) != bad {
				t.Errorf("%s: %s was rewritten:\n%s", name, filepath.Base(p), after)
			}
		}
	}
}

func TestConfigListSaysWhetherTheAgentUsesOneFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dynamic.yml")
	if err := os.WriteFile(file, []byte("http: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{dir: false, file: true} {
		a := &App{cfg: &Config{ConfigPath: path, BackupDir: t.TempDir()}}
		rec := httptest.NewRecorder()
		a.configsReadHandler(rec, httptest.NewRequest(http.MethodGet, "/api/configs", nil))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if got, ok := body["single"].(bool); !ok || got != want {
			t.Errorf("%s: single = %v, want %v", filepath.Base(path), body["single"], want)
		}
	}
}
