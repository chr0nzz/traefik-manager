package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const profileFile = `http:
  routers:
    plain: {rule: a, service: s, tls: {}}
    named: {rule: b, service: s, tls: {options: default}}
    other: {rule: c, service: s, tls: {options: modern}}
    none: {rule: d, service: s}
    nulled: {rule: e, service: s, tls: }
    resolver: {rule: f, service: s, tls: {certResolver: le}}
tcp:
  routers:
    db: {rule: "HostSNI(` + "`db`" + `)", service: s, tls: {}}
    through: {rule: "HostSNI(` + "`t`" + `)", service: s, tls: {passthrough: true}}
`

const profiles = `tls:
  options:
    default: {%s}
    modern: {minVersion: VersionTLS12}
`

const mutual = "clientAuth: {caFiles: [/ca.crt], clientAuthType: RequireAndVerifyClientCert}"

const staticPoints = `entryPoints:
  web: {address: ":80"}
  websecure:
    address: ":443"
    http:
      middlewares: ["auth@file", gzip@docker]
      tls: {options: modern}
  internal:
    http: {tls: {certResolver: le}}
`

func (h *entityGate) static(text string) {
	path := filepath.Join(h.dir, "traefik.yml")
	os.WriteFile(path, []byte(text), 0o644)
	h.env["STATIC_CONFIG_PATH"] = path
}

func (h *entityGate) deleteTLS(name, more string) *httptest.ResponseRecorder {
	return h.do("DELETE", "/api/tls-options/"+name+"?x=1"+more, "", nil)
}

func answered(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return out
}

func TestRemovingTheDefaultProfileNamesItsRoutes(t *testing.T) {
	covered := "db, disabled-route, named, plain, resolver"
	off := `disabled_routes: {"disabled-route": {"protocol": "http", "router": {"tls": {}}, "service": {}}, "agent_a1::far": {"protocol": "http", "router": {"tls": {}}}, "off2": {"protocol": "http", "router": {"tls": {"options": "modern"}}}}` + "\n"
	for name, tc := range map[string]struct {
		profile, file, static, routes, text string
		code                                int
	}{
		"client certificates":            {mutual, profileFile, "", covered, "no longer ask for a client certificate", 409},
		"only CA files":                  {"clientAuth: {caFiles: [/ca.crt]}", profileFile, "", covered, "no longer ask for a client certificate", 409},
		"certificates, no route in file": {mutual, "", "", "disabled-route", "client certificate", 409},
		"other settings":                 {"minVersion: VersionTLS13", profileFile, "", covered, "TLS defaults of Traefik", 409},
		"no certificate wanted":          {"clientAuth: {clientAuthType: NoClientCert}", profileFile, "", covered, "TLS defaults of Traefik", 409},
		"entry point with TLS":           {mutual, profileFile, "entryPoints: {a: {http: {tls: {}}}}\n", "db, disabled-route, named, none, nulled (+2)", "client certificate", 409},
		"entry point with a profile":     {mutual, profileFile, "entryPoints: {a: {http: {tls: {options: modern}}}}\n", covered, "client certificate", 409},
	} {
		h := newEntityGate(t, tc.file+fmt.Sprintf(profiles, tc.profile), "http: {}\n", off)
		h.static(tc.static)
		before := h.files()
		for what, call := range map[string]func(more bool) *httptest.ResponseRecorder{
			"delete": func(force bool) *httptest.ResponseRecorder {
				return h.deleteTLS("default", map[bool]string{true: "&force=true"}[force])
			},
			"rename": func(force bool) *httptest.ResponseRecorder {
				return h.saveTLS(map[string]any{"name": "strict", "originalName": "default", "minVersion": "", "force": force})
			},
		} {
			w := call(false)
			out := answered(t, w)
			if w.Code != tc.code || out["needsConfirm"] != true || !strings.Contains(out["message"].(string), tc.text) || !strings.Contains(out["message"].(string), tc.routes+". Without") {
				t.Errorf("%s, %s: %d %s", name, what, w.Code, w.Body)
			}
			if h.files() != before {
				t.Fatalf("%s, %s: written without a confirmation", name, what)
			}
			if w := call(true); w.Code != 200 || strings.Contains(h.files()[0], "    default:") {
				t.Errorf("%s, forced %s: %d %s\n%s", name, what, w.Code, w.Body, h.files()[0])
			}
			os.WriteFile(h.cfg, []byte(before[0]), 0o644)
		}
	}
}

func TestADefaultProfileNobodyNeedsIsDeletedAtOnce(t *testing.T) {
	h := newEntityGate(t, "http: {routers: {a: {rule: a, service: s}}}\n"+fmt.Sprintf(profiles, "minVersion: VersionTLS13"), "http: {}\n", "")
	if w := h.deleteTLS("default", ""); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	h = newEntityGate(t, fmt.Sprintf(profiles, mutual), "http: {}\n", "")
	if w := h.deleteTLS("default", ""); w.Code != 409 || !strings.Contains(w.Body.String(), "Every route without a TLS profile of its own") {
		t.Errorf("certificates without a route: %d %s", w.Code, w.Body)
	}
	h = newEntityGate(t, profileFile+fmt.Sprintf(profiles, mutual), "http: {}\n", "")
	if w := h.saveTLS(map[string]any{"name": "default", "originalName": "default", "minVersion": "VersionTLS13"}); w.Code != 200 {
		t.Errorf("an edit in place: %d %s", w.Code, w.Body)
	}
	if w := h.saveTLS(map[string]any{"name": "default", "originalName": "default", "configFile": "b.yml"}); w.Code != 200 {
		t.Errorf("a move to another file: %d %s", w.Code, w.Body)
	}
}

func TestEntryPointsCountAsUsers(t *testing.T) {
	for name, static := range map[string]string{
		"plain":   staticPoints,
		"anchors": strings.Replace("x: &m [auth]\n"+staticPoints, `["auth@file", gzip@docker]`, "*m", 1),
		"toml":    "[entryPoints.web]\naddress = \":80\"\n[entryPoints.websecure.http]\nmiddlewares = [\"auth@file\", \"gzip@docker\"]\ntls.options = \"modern\"\n",
		"case":    strings.Replace(staticPoints, "entryPoints:", "entrypoints:", 1),
	} {
		h := newEntityGate(t, mwFileA+fmt.Sprintf(profiles, mutual), mwFileB, "")
		h.static(static)
		before := h.files()
		out := answered(t, h.form("/delete-middleware/auth"))
		if fmt.Sprint(out["entryPoints"]) != "[websecure]" || !strings.Contains(out["message"].(string), "use it in the static config: websecure") || !strings.Contains(fmt.Sprint(out["inUseBy"]), "websecure") {
			t.Errorf("%s: %v", name, out)
		}
		h.refuses(name+": rename", h.editMw("auth", "login", "basicAuth: {users: [\"a:b\"]}"), 409, "static config: websecure")
		h.refuses(name+": profile", h.deleteTLS("modern", ""), 409, "static config: websecure")
		h.refuses(name+": renamed profile", h.saveTLS(map[string]any{"name": "new", "originalName": "modern"}), 409, "static config: websecure")
		if h.files() != before {
			t.Errorf("%s: written", name)
		}
		if w := h.editMw("auth", "auth", "basicAuth: {users: [\"c:d\"]}"); w.Code != 200 {
			t.Errorf("%s: an edit in place: %d %s", name, w.Code, w.Body)
		}
		if w := h.form("/delete-middleware/auth", "force", "true"); w.Code != 200 {
			t.Errorf("%s: forced: %d %s", name, w.Code, w.Body)
		}
		if w := h.form("/delete-middleware/allow", "mwProtocol", "tcp"); w.Code != 200 {
			t.Errorf("%s: a tcp middleware: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestOddStaticConfigsCountNothing(t *testing.T) {
	for _, static := range []string{"", "entryPoints: [web]\n", "entryPoints: {web: {http: {middlewares: {auth: 1}, tls: false}}}\n", "entryPoints: {web: {http: }}\n", "[entryPoints.web]\n", "a: &a [*a]\n", "entryPoints: {<<: {}}\n"} {
		h := newEntityGate(t, "http:\n  middlewares:\n    auth: {compress: {}}\n", "http: {}\n", "")
		h.static(static)
		if w := h.form("/delete-middleware/auth"); w.Code != 200 {
			t.Errorf("%q: %d %s", static, w.Code, w.Body)
		}
	}
}

func TestAStaticConfigNobodyCanReadAsksBeforeADelete(t *testing.T) {
	for name, static := range map[string]string{"list": "- a\n", "broken": "entryPoints: [\n", "broken TOML": "[entryPoints\n", "not UTF-8": "a: \xff\n"} {
		h := newEntityGate(t, "http:\n  middlewares:\n    auth: {compress: {}}\ntcp:\n  middlewares:\n    allow: {ipAllowList: {sourceRange: [10.0.0.0/8]}}\n", "http: {}\n", "")
		h.static(static)
		before := h.files()
		w := h.form("/delete-middleware/auth")
		if out := answered(t, w); w.Code != 409 || out["needsConfirm"] != true || !strings.Contains(out["message"].(string), "static config cannot be read") || h.files() != before {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		if w := h.form("/delete-middleware/allow", "mwProtocol", "tcp"); w.Code != 200 {
			t.Errorf("%s, tcp: %d %s", name, w.Code, w.Body)
		}
		if w := h.form("/delete-middleware/auth", "force", "true"); w.Code != 200 {
			t.Errorf("%s, forced: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestAMissingStaticConfigAsksNothing(t *testing.T) {
	for _, folder := range []bool{false, true} {
		h := newEntityGate(t, "http:\n  middlewares:\n    auth: {compress: {}}\n", "http: {}\n", "")
		path := filepath.Join(h.dir, "nowhere.yml")
		if folder {
			os.Mkdir(path, 0o755)
		}
		h.env["STATIC_CONFIG_PATH"] = path
		if w := h.form("/delete-middleware/auth"); w.Code != 200 {
			t.Errorf("folder %v: %d %s", folder, w.Code, w.Body)
		}
	}
}

func TestAgentEntryPointsCountAsUsers(t *testing.T) {
	content, _ := json.Marshal(map[string]any{"content": staticPoints})
	files, _ := json.Marshal(map[string]any{"single": false, "files": []any{map[string]any{"name": "dynamic.yml", "content": "http:\n  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n" + fmt.Sprintf(profiles, "")}}})
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST":
			posts++
			w.Write([]byte("{}"))
		case r.URL.Path == "/api/static":
			w.Write(content)
		case r.URL.Path == "/api/configs":
			w.Write(files)
		default:
			w.Write([]byte("{}"))
		}
	}))
	defer srv.Close()
	h := agentGate(t, map[string]string{"a1": srv.URL})
	host := filepath.Join(h.dir, "traefik.yml")
	os.WriteFile(host, []byte("entryPoints: {onlyhost: {http: {middlewares: [auth]}}}\n"), 0o644)
	h.env["STATIC_CONFIG_PATH"] = host
	if w := h.do("POST", "/delete-middleware/auth", "agent_id=a1", formHeaders); w.Code != 409 || !strings.Contains(w.Body.String(), "websecure") || strings.Contains(w.Body.String(), "onlyhost") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := h.do("DELETE", "/api/tls-options/modern?server=a1", "", nil); w.Code != 409 || !strings.Contains(w.Body.String(), "websecure") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if posts != 0 {
		t.Errorf("%d writes", posts)
	}
}

func TestAPluginMayBeTheSignIn(t *testing.T) {
	file := `http:
  routers:
    a: {rule: a, service: s, middlewares: [oidc]}
    b: {rule: b, service: s, middlewares: [wrap]}
    c: {rule: c, service: s, middlewares: [gzip]}
  middlewares:
    oidc: {plugin: {traefikoidc: {x: 1}}}
    wrap: {chain: {middlewares: [oidc, gzip]}}
    both: {chain: {middlewares: [oidc, auth]}}
    auth: {basicAuth: {users: ["a:b"]}}
    gzip: {compress: {}}
`
	h := newEntityGate(t, file, "http: {}\n", "")
	out := answered(t, h.form("/delete-middleware/oidc"))
	if fmt.Sprint(out["mayOpen"]) != "[a b]" || out["opens"] != nil || !strings.Contains(out["warning"].(string), "If that plugin does the sign-in, these routes lose it: a, b") {
		t.Errorf("%v", out)
	}
	if out = answered(t, h.form("/delete-middleware/gzip")); out["mayOpen"] != nil || out["warning"] != nil {
		t.Errorf("gzip: %v", out)
	}
	if out = answered(t, h.form("/delete-middleware/wrap")); fmt.Sprint(out["mayOpen"]) != "[b]" {
		t.Errorf("chain: %v", out)
	}
}
