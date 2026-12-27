package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const tlsFileA = `# by hand
http:
  routers:
    web: {rule: a, service: s, tls: {options: strict}}
    file: {rule: b, service: s, tls: {options: strict@file}}
    docker: {rule: c, service: s, tls: {options: strict@docker}}
tcp:
  routers:
    db: {rule: d, service: s, tls: {options: strict}}
tls:
  options:
    # the good one
    strict:
      minVersion: VersionTLS12  # note
      disableSessionTickets: true
      clientAuth:
        caFiles:
          - /certs/ca.pem
      future: {x: 1}
    unused: {minVersion: VersionTLS13}
`

const tlsFileB = "http:\n  routers:\n    far: {rule: e, service: s, tls: {options: strict}}\ntls:\n  options:\n    second: {minVersion: VersionTLS12, clientAuth: {caFiles: ['/a.pem', \"/b.pem\"]}}\n"

const tlsOff = `disabled_routes: {"off": {"protocol": "http", "router": {"rule": "x", "service": "s", "tls": {"options": "strict"}}, "service": {}}, "agent_a1::far": {"protocol": "tcp", "router": {"tls": {"options": "strict"}}}}
`

func (h *entityGate) shownProfile(name, server string) map[string]any {
	h.t.Helper()
	w := h.call("GET", "/api/tls-options?server="+server, nil)
	var rows []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || w.Code != 200 {
		h.t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, r := range rows {
		if r["name"] == name {
			body := map[string]any{"originalName": name, "server": server}
			for _, k := range []string{"name", "configFile", "minVersion", "maxVersion", "sniStrict", "cipherSuites", "curvePreferences", "alpnProtocols", "clientAuthType", "clientAuthCAs"} {
				body[k] = r[k]
			}
			return body
		}
	}
	h.t.Fatalf("%s is not listed: %v", name, rows)
	return nil
}

func with(body map[string]any, more ...any) map[string]any {
	out := map[string]any{}
	for k, v := range body {
		out[k] = v
	}
	for i := 0; i < len(more); i += 2 {
		out[more[i].(string)] = more[i+1]
	}
	return out
}

func (h *entityGate) saveTLS(body map[string]any) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.call("POST", "/api/tls-options", body)
}

func TestTLSProfileKeepsWhatTheFormDoesNotShow(t *testing.T) {
	h := newEntityGate(t, tlsFileA, tlsFileB, "")
	before := h.files()
	form := h.shownProfile("strict", "")
	if w := h.saveTLS(form); w.Code != 200 || h.files() != before {
		t.Errorf("an unchanged save changed the file: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	if w := h.saveTLS(with(form, "minVersion", "VersionTLS13")); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, kept := range []string{"minVersion: VersionTLS13", "disableSessionTickets: true", "- /certs/ca.pem", "future: {x: 1}", "# the good one"} {
		if !strings.Contains(h.files()[0], kept) {
			t.Errorf("%q is gone\n%s", kept, h.files()[0])
		}
	}
	if w := h.saveTLS(with(form, "clientAuthType", "NoClientCert")); w.Code != 200 || strings.Contains(h.files()[0], "clientAuth") {
		t.Errorf("client certificates turned off on purpose: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestTLSProfileRenameTouchesOnlyItsRoutes(t *testing.T) {
	h := newEntityGate(t, tlsFileA, tlsFileB, tlsOff)
	if w := h.saveTLS(with(h.shownProfile("strict", ""), "name", "modern")); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	now := h.files()
	for _, line := range []string{"web: {rule: a, service: s, tls: {options: modern}}", "file: {rule: b, service: s, tls: {options: modern}}", "docker: {rule: c, service: s, tls: {options: strict@docker}}", "db: {rule: d, service: s, tls: {options: modern}}", "disableSessionTickets: true"} {
		if !strings.Contains(now[0], line) {
			t.Errorf("%q missing\n%s", line, now[0])
		}
	}
	if !strings.Contains(now[1], "far: {rule: e, service: s, tls: {options: modern}}") {
		t.Errorf("%s", now[1])
	}
	s, _ := h.api.readableSettings()
	off, _ := dictSetting(s, "disabled_routes")
	for key, want := range map[string]string{"off": "modern", "agent_a1::far": "strict"} {
		snap, _ := off.Get(key)
		router, _ := snap.(yamlrt.Map).Get("router")
		tls, _ := router.(yamlrt.Map).Get("tls")
		if got, _ := tls.(yamlrt.Map).Get("options"); got != want {
			t.Errorf("disabled %s uses %v, want %s", key, got, want)
		}
	}
}

func TestTLSProfilesAreNotReplaced(t *testing.T) {
	h := newEntityGate(t, tlsFileA, tlsFileB, tlsOff)
	before := h.files()
	h.refuses("new over an old one", h.saveTLS(map[string]any{"name": "strict", "originalName": "", "minVersion": "VersionTLS10"}), 409, "A TLS profile named strict already exists")
	h.refuses("new over one in the other file", h.saveTLS(map[string]any{"name": "second", "originalName": ""}), 409, "already exists")
	h.refuses("rename onto another", h.saveTLS(with(h.shownProfile("unused", ""), "name", "strict")), 409, "already exists")
	h.refuses("minimum above the stored maximum", h.saveTLS(map[string]any{"name": "unused", "originalName": "unused", "configFile": "dynamic.yml", "maxVersion": "VersionTLS12"}), 400, "must not be above")
	h.refuses("file", h.saveTLS(map[string]any{"name": "a", "configFile": "../x.yml"}), 400, "cannot be used")
	h.refuses("delete, file", h.call("DELETE", "/api/tls-options/unused?configFile=/etc/passwd", nil), 400, "cannot be used")
	h.refuses("server", h.saveTLS(map[string]any{"name": "a", "server": "zz"}), 404, "Agent not found")
	h.refuses("delete, server", h.call("DELETE", "/api/tls-options/unused?server=zz", nil), 404, "Agent not found")
	h.refuses("list, server", h.call("GET", "/api/tls-options?server=zz", nil), 404, "Agent not found")
	h.refuses("list body", h.do("POST", "/api/tls-options", `["a"]`, nil), 400, "Invalid request body")
	h.refuses("number as name", h.saveTLS(map[string]any{"name": 5}), 400, "Invalid request body")
	h.refuses("in use", h.call("DELETE", "/api/tls-options/strict?configFile=dynamic.yml", nil), 409, "strict is still used by db, far, file, off, web")
	if h.files() != before {
		t.Errorf("a refused request changed a file\n%s", h.files())
	}
	os.WriteFile(h.b, []byte("tls: [\n"), 0o644)
	h.refuses("rename with a broken file", h.saveTLS(map[string]any{"name": "x", "originalName": "strict", "configFile": "dynamic.yml"}), 409, "b.yml could not be parsed")
	h.refuses("delete with a broken file", h.call("DELETE", "/api/tls-options/unused?configFile=dynamic.yml", nil), 409, "b.yml could not be parsed")
	if h.files()[0] != before[0] {
		t.Error("a half-done edit")
	}
}

func TestTLSProfileWithoutAnOriginalNameIsAPartialEdit(t *testing.T) {
	h := newEntityGate(t, tlsFileA, tlsFileB, "")
	if w := h.saveTLS(map[string]any{"name": "second", "sniStrict": true}); w.Code != 200 || strings.Contains(h.files()[0], "second") || !strings.Contains(h.files()[1], "sniStrict: true") || !strings.Contains(h.files()[1], "/b.pem") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, h.files())
	}
}

func TestTLSProfileWithAnOddCommentIsListed(t *testing.T) {
	odd := "tls:\n  options:\n    a: {minVersion: VersionTLS12,\n      # inside\n      sniStrict: true}\n"
	h := newEntityGate(t, odd, tlsFileB, "")
	if w := h.do("GET", "/api/tls-options", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"minVersion":"VersionTLS12"`) || !strings.Contains(w.Body.String(), `sniStrict: true`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestTLSProfileMovesWithItsFile(t *testing.T) {
	h := newEntityGate(t, tlsFileA, strings.Replace(tlsFileB, "'/a.pem'", `'{{ env "CA" }}'`, 1), "")
	if w := h.saveTLS(map[string]any{"name": "second", "originalName": "second", "configFile": "dynamic.yml", "sniStrict": true}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	now := h.files()
	if strings.Contains(now[1], "second") || strings.Contains(now[0], "__TM_") {
		t.Errorf("%s", now)
	}
	for _, kept := range []string{"second:", "sniStrict: true", `- '{{ env "CA" }}'`, `- "/b.pem"`} {
		if !strings.Contains(now[0], kept) {
			t.Errorf("%q is gone\n%s", kept, now[0])
		}
	}
	h = newEntityGate(t, tlsFileA, tlsFileB, "")
	if w := h.saveTLS(map[string]any{"name": "second", "originalName": "second", "maxVersion": "VersionTLS13"}); w.Code != 200 || strings.Contains(h.files()[0], "second") || !strings.Contains(h.files()[1], "maxVersion: VersionTLS13") {
		t.Errorf("an edit without a file name stays in its file: %d %s\n%s", w.Code, w.Body, h.files())
	}
}

func TestAgentTLSProfiles(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", tlsFileA, "b.yml", tlsFileB)
	h := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	var pushed []string
	h.api.Pushed = func(agentID, action string) { pushed = append(pushed, agentID+" "+action) }
	form := h.shownProfile("strict", "a1")
	if w := h.saveTLS(form); w.Code != 200 || f.files["dynamic.yml"] != tlsFileA {
		t.Errorf("an unchanged save: %d %s\n%s", w.Code, w.Body, f.files["dynamic.yml"])
	}
	if w := h.saveTLS(with(form, "name", "modern")); w.Code != 200 || !strings.Contains(f.files["b.yml"], "options: modern") || !strings.Contains(f.files["dynamic.yml"], "strict@docker") {
		t.Errorf("rename: %d %s\n%s", w.Code, w.Body, f.files["b.yml"])
	}
	if w := h.call("DELETE", "/api/tls-options/unused?server=a1&configFile=dynamic.yml", nil); w.Code != 200 || strings.Contains(f.files["dynamic.yml"], "unused") {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
	if strings.Join(pushed, ", ") != "a1 tls options save, a1 tls options save, a1 tls options delete" {
		t.Errorf("pushed %v", pushed)
	}
	f = newFileAgent(t, true, "only.yml", tlsFileA)
	h = &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	if w := h.saveTLS(map[string]any{"name": "fresh", "sniStrict": true, "configFile": "new.yml", "server": "a1"}); w.Code != 200 || len(f.files) != 1 || !strings.Contains(f.files["only.yml"], "disableSessionTickets") || !strings.Contains(f.files["only.yml"], "fresh:") {
		t.Errorf("single file agent: %d %s, files %v", w.Code, w.Body, f.names)
	}
}

func TestTLSProfileEditsShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newEntityGate(t, strings.Replace(raceBase, "service: s,", "service: s, tls: {options: t0},", 1)+"tls:\n  options:\n    t0: {minVersion: VersionTLS12}\n", tlsFileB, "")
	const n = 25
	cfg := raceV1(t, h, py, 2*n, func(i int) {
		if w := h.saveTLS(map[string]any{"name": fmt.Sprintf("t%d", i+1), "originalName": fmt.Sprintf("t%d", i)}); w.Code != 200 {
			t.Fatalf("rename %d: %d %s", i, w.Code, w.Body)
		}
		if w := h.saveTLS(map[string]any{"name": fmt.Sprintf("keep%d", i), "sniStrict": true}); w.Code != 200 {
			t.Fatalf("save %d: %d %s", i, w.Code, w.Body)
		}
	})
	options := cfg.M["tls"].(*routes.Dict).M["options"].(*routes.Dict)
	if options.Len() != n+1 || !options.Has(fmt.Sprintf("t%d", n)) {
		t.Errorf("profiles lost: %v", options.Keys)
	}
}

func TestTLSProfilesInNewFilesAreListed(t *testing.T) {
	h := newEntityGate(t, tlsFileA, tlsFileB, "")
	tree := filepath.Join(t.TempDir(), "dynamic")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, "first.yml"), []byte(tlsFileB), 0o644); err != nil {
		t.Fatal(err)
	}
	delete(h.env, "CONFIG_PATHS")
	h.env["CONFIG_DIR"] = tree
	h.shownProfile("second", "")
	if w := h.saveTLS(map[string]any{"name": "pq-only", "configFile": "pq.yml", "minVersion": "VersionTLS13"}); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(tree, "pq.yml")); err != nil {
		t.Fatal(err)
	}
	h.shownProfile("pq-only", "")
	if err := os.WriteFile(filepath.Join(tree, "hand.yml"), []byte("tls: {options: {by-hand: {minVersion: VersionTLS12}}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.shownProfile("by-hand", "")
}
