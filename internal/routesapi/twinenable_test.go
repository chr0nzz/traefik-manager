package routesapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSwitchingOnNeverReplacesALiveRoute(t *testing.T) {
	const none = "http:\n  routers:\n    keep: {rule: Host(`k`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
	live := func(name string) string { return strings.Replace(none, "keep", name, 1) }
	for _, tc := range []struct {
		name, first, second string
		proto               string
		status              int
		file                string
	}{
		{"same file", live("app"), none, "http", 409, "dynamic.yml"},
		{"another file", none, live("app"), "http", 409, "b.yml"},
		{"under a merge key", none, "x: &r {app: {rule: a, service: s}}\nhttp:\n  routers:\n    <<: *r\n", "http", 409, "b.yml"},
		{"quoted, with comments and CR LF", none, "# x\r\nhttp:\r\n  routers:\r\n    \"app\": # y\r\n      rule: a\r\n", "http", 409, "b.yml"},
		{"another protocol", none, live("app"), "tcp", 200, ""},
		{"another name", none, live("app2"), "http", 200, ""},
		{"a service of that name", none, strings.Replace(none, "    s:", "    app:", 1), "http", 200, ""},
		{"another file that is broken", none, "http: [\n", "http", 200, ""},
	} {
		saved := func(key string) string {
			return "disabled_routes:\n  " + key + ": {protocol: " + tc.proto + ", router: {rule: kept-rule, service: app}, service: {loadBalancer: {servers: [{url: 'kept:1'}]}}, configFile: dynamic.yml}\n"
		}
		check := func(side string, w *httptest.ResponseRecorder, changed bool, manager string) {
			t.Helper()
			if w.Code != tc.status || tc.status == 409 && (!strings.Contains(w.Body.String(), "app was not switched on: "+tc.file+" already has a live HTTP route")) {
				t.Errorf("%s, %s: %d %s", side, tc.name, w.Code, w.Body)
			}
			if refused := tc.status == 409; changed == refused || strings.Contains(manager, "kept-rule") != refused {
				t.Errorf("%s, %s: file changed %v, manager.yml\n%s", side, tc.name, changed, manager)
			}
		}
		h := newEntityGate(t, tc.first, tc.second, saved("dynamic.yml::app"))
		before := h.files()
		w := h.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": true}`, nil)
		check("host", w, h.files() != before, h.manager())
		if tc.name == "another file that is broken" {
			continue
		}
		f := newFileAgent(t, false, "dynamic.yml", tc.first, "b.yml", tc.second)
		a := agentGate(t, map[string]string{"a1": f.srv.URL})
		text, _ := readSettings(a.settings)
		os.WriteFile(a.settings, []byte(string(text)+saved("agent_a1::dynamic.yml::app")), 0o600)
		w = a.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": true, "agent_id": "a1"}`, nil)
		text, _ = readSettings(a.settings)
		check("agent", w, len(f.posts) != 0, string(text))
	}
}

func TestSwitchingOnComparesTemplatesInNames(t *testing.T) {
	const live = "http:\n  routers:\n    '{{ env \"N\" }}': {rule: a, service: s}\n"
	h := newEntityGate(t, live, mwFileB, "disabled_routes:\n  'dynamic.yml::{{ env \"N\" }}': {protocol: http, router: {rule: kept-rule, service: s}, service: {}, configFile: dynamic.yml}\n")
	w := h.do("POST", `/api/routes/dynamic.yml::%7B%7B%20env%20%22N%22%20%7D%7D/toggle`, `{"enable": true}`, nil)
	if w.Code != 409 || h.files()[0] != live {
		t.Errorf("%d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestAFileThatCannotBeReadStopsANewLiveName(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	const live = "http:\n  routers:\n    app: {rule: a, service: s}\n"
	h := newEntityGate(t, "http:\n  routers: {}\n", live, "disabled_routes:\n  'dynamic.yml::app': {protocol: http, router: {rule: kept-rule, service: s}, service: {}, configFile: dynamic.yml}\n")
	os.Chmod(h.b, 0)
	defer os.Chmod(h.b, 0o600)
	before := h.files()
	for name, ask := range map[string]func() *httptest.ResponseRecorder{
		"switched on": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": true}`, nil)
		},
		"new route": func() *httptest.ResponseRecorder {
			return h.do("POST", "/save", "serviceName=fresh&protocol=http&targetIp=10.0.0.1&targetPort=80&subdomain=x&configFile=dynamic.yml", formHeaders)
		},
		"new name in the editor": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/x/raw", `{"content": "http:\n  routers:\n    x: {rule: a, service: api@internal}\n"}`, nil)
		},
	} {
		w := ask()
		if name == "new name in the editor" && w.Code == 404 {
			continue
		}
		if w.Code != 409 || !strings.Contains(w.Body.String(), "b.yml") || h.files() != before || !strings.Contains(h.manager(), "kept-rule") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	os.Chmod(h.b, 0o600)
	os.WriteFile(h.b, []byte("http: [\n"), 0o600)
	if w := h.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": true}`, nil); w.Code != 200 {
		t.Errorf("a broken file stops it: %d %s", w.Code, w.Body)
	}
}

func TestAnAgentFileThatCannotBeReadStopsANewLiveName(t *testing.T) {
	const saved = "disabled_routes:\n  'agent_a1::dynamic.yml::app': {protocol: http, router: {rule: kept-rule, service: s}, service: {}, configFile: dynamic.yml}\n"
	for _, hidden := range []bool{true, false} {
		f := newFileAgent(t, false, "dynamic.yml", twinFile+"  middlewares:\n    m: {compress: {}}\n")
		if hidden {
			f.unreadable = []any{map[string]any{"name": "locked.yml", "code": "file_unreadable", "error": "permission denied"}}
		}
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		h.appendSettings(t, saved)
		for name, ask := range map[string]func() *httptest.ResponseRecorder{
			"a middleware deleted": func() *httptest.ResponseRecorder {
				return h.do("POST", "/delete-middleware/m", "agent_id=a1&configFile=dynamic.yml", formHeaders)
			},
			"new route": func() *httptest.ResponseRecorder {
				return h.do("POST", "/save", "agent_id=a1&serviceName=fresh&protocol=http&targetIp=10.0.0.1&targetPort=80&subdomain=x&configFile=dynamic.yml", formHeaders)
			},
			"switched on": func() *httptest.ResponseRecorder {
				return h.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": true, "agent_id": "a1"}`, nil)
			},
		} {
			f.posts = nil
			w := ask()
			if hidden && (w.Code != 409 || !strings.Contains(w.Body.String(), "locked.yml") || len(f.posts) != 0) || !hidden && w.Code != 200 {
				t.Errorf("hidden %v, %s: %d %s", hidden, name, w.Code, w.Body)
			}
		}
	}
}

func TestTheRawPromptNamesEntryPointAndDockerRoutes(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/http/middlewares" {
			w.Write([]byte(`[{"name":"m@file","usedBy":["web@file","box@docker"]},{"name":"n@file","usedBy":["web@file"]}]`))
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer traefik.Close()
	const file = "http:\n  routers:\n    web: {rule: a, service: api@internal, middlewares: [m, n], entryPoints: [int]}\n    two: {rule: b, service: api@internal, entryPoints: [web]}\n" +
		"  middlewares:\n    m: {headers: {frameDeny: true}}\n    n: {headers: {browserXssFilter: true}}\n"
	for _, tc := range []struct{ name, static, from, to, want string }{
		{"Docker", "", "frameDeny: true", "frameDeny: false", `"box@docker"`},
		{"entry point", "entryPoints: {web: {address: ':80', http: {middlewares: ['n@file']}}}\n", "browserXssFilter: true", "browserXssFilter: false", `"two"`},
		{"nobody else", "", "browserXssFilter: true", "browserXssFilter: false", ""},
	} {
		h := newEntityGate(t, file, "http: {}\n", "")
		h.env["TRAEFIK_API_URL"] = traefik.URL
		text, _ := os.ReadFile(h.settings)
		os.WriteFile(h.settings, []byte(strings.Replace(string(text), "http://127.0.0.1:1", traefik.URL, 1)), 0o600)
		static := filepath.Join(h.dir, "traefik.yml")
		os.WriteFile(static, []byte(tc.static), 0o600)
		h.env["STATIC_CONFIG_PATH"] = static
		body, _ := json.Marshal(map[string]any{"content": strings.Replace(strings.Split(file, "    two:")[0]+file[strings.Index(file, "  middlewares:"):], tc.from, tc.to, 1)})
		w := h.do("POST", "/api/routes/dynamic.yml::web/raw", string(body), map[string]string{"Content-Type": "application/json"})
		if got := w.Body.String(); tc.want == "" && w.Code != 200 || tc.want != "" && (w.Code != 409 || !strings.Contains(got, "needsConfirm") || !strings.Contains(got, tc.want)) {
			t.Errorf("%s: %d %s", tc.name, w.Code, got)
		}
	}
}
