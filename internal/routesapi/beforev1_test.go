package routesapi

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var oddBodies = map[string]string{
	"date":        "headers: {customResponseHeaders: {X-Day: 2026-12-23}}",
	"tag":         "headers: {customResponseHeaders: {X-Day: !!str 5}}",
	"tab":         "compress:\t{}",
	"marker":      "headers: {customResponseHeaders: {X-A: __TM_TPL_1__}}",
	"anchor":      "headers: {customResponseHeaders: {X-A: &a b, X-B: *a}}",
	"wrapped tab": "http:\n  middlewares:\n    x:\n      compress:\t{}",
	"wrapped tag": "http: {middlewares: {x: {headers: {customResponseHeaders: {X-Day: !!str 5}}}}}",
}

func mwForm(h *helpGate, fields ...string) *httptest.ResponseRecorder {
	v := url.Values{}
	for i := 0; i+1 < len(fields); i += 2 {
		v.Set(fields[i], fields[i+1])
	}
	return h.do("POST", "/save-middleware", v.Encode(), formHeaders)
}

func TestBodiesOfV1NeverReplaceATakenMiddleware(t *testing.T) {
	for name, body := range oddBodies {
		h := newEntityGate(t, mwFileA, mwFileB, "")
		before := h.files()
		h.refuses(name+" as a new one", h.saveMw("auth", body), 409, "A middleware named auth already exists")
		h.refuses(name+" in the other file", h.saveMw("second", body), 409, "already exists")
		h.refuses(name+" as a rename", h.editMw("gzip", "auth", body), 409, "already exists")
		h.refuses(name+" with a bad name", h.saveMw("a/b", body), 400, "cannot contain")
		h.refuses(name+" for an unknown agent", h.saveMw("fresh", body, "agent_id", "nope"), 404, "Agent not found")
		h.refuses(name+" into a refused file", h.saveMw("fresh", body, "configFile", "../x.yml"), 400, "cannot be used")
		for _, ok := range [][]string{{"middlewareName", "fresh"}, {"middlewareName", "gzip", "isMwEdit", "true", "originalMwId", "gzip"}} {
			if h.files() != before {
				t.Fatalf("%s: a refused save changed a file", name)
			}
			h = newEntityGate(t, mwFileA, mwFileB, "")
			w := mwForm(h.helpGate, append(ok, "middlewareContent", body)...)
			if now := h.files(); w.Code != 200 || now[1] != before[1] || !strings.Contains(now[0], ok[1]+":") || !strings.Contains(now[0], "auth: {basicAuth") {
				t.Errorf("%s %v: answered %d %s\n%s", name, ok, w.Code, w.Body, now[0])
			}
			h = newEntityGate(t, mwFileA, mwFileB, "")
		}
	}
}

func TestATCPBlockOfV1IsCheckedAgainstTCPNames(t *testing.T) {
	h := newEntityGate(t, mwFileA, mwFileB, "")
	block := "tcp: {middlewares: {x: {inFlightConn: {amount: !!int 5}}}}"
	h.refuses("tcp name", h.saveMw("allow", block), 409, "already exists")
	if w := mwForm(h.helpGate, "middlewareName", "auth", "middlewareContent", block); w.Code != 200 {
		t.Errorf("a name taken in HTTP only: %d %s", w.Code, w.Body)
	}
}

const oddFile = `x: &users ["a:b"]
base: &base
  basicAuth: {users: *users}
common: &common
  middlewares: &mws
    merged: {compress: {}}
http:
  middlewares:
    <<: *mws
    auth: *base
  services: {api: {loadBalancer: {servers: [&s {url: "http://a"}, *s]}}}
tls:
  options: &opts {strict: {sniStrict: true}}
`

func TestTakenNamesInFilesOfV1AreRefused(t *testing.T) {
	h := newEntityGate(t, oddFile, mwFileB, "")
	before := h.files()
	h.refuses("middleware", h.saveMw("auth", "compress: {}"), 409, "already exists")
	h.refuses("merged middleware", h.saveMw("merged", "compress: {}"), 409, "already exists")
	h.refuses("service", h.call("POST", "/api/services", svc("api", "", "loadBalancer", "http://x")), 409, "already exists")
	h.refuses("renamed service", h.call("POST", "/api/services", svc("api", "other", "loadBalancer", "http://x")), 409, "already exists")
	h.refuses("tls profile", h.saveTLS(map[string]any{"name": "strict", "originalName": ""}), 409, "already exists")
	if h.files() != before {
		t.Error("a refused save changed a file")
	}
	w := mwForm(h.helpGate, "middlewareName", "fresh", "middlewareContent", "compress: {}")
	now := h.files()
	if w.Code != 200 || now[1] != before[1] || strings.Replace(now[0], "    fresh:\n      compress: {}\n", "", 1) != before[0] {
		t.Errorf("a free name: %d %s\n%s", w.Code, w.Body, now[0])
	}
}

func TestTakenNamesInAgentFilesOfV1AreRefused(t *testing.T) {
	f := newFileAgent(t, false, "dynamic.yml", oddFile, "b.yml", mwFileB)
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	for _, name := range []string{"auth", "merged", "second"} {
		if w := agentMw(h, "", name, "compress: {}", "b.yml"); w.Code != 409 || !strings.Contains(w.Body.String(), "already exists") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(f.posts) != 0 {
		t.Errorf("written %v", f.posts)
	}
}

func TestMarkersInATLSProfileDoNotSkipTheChecks(t *testing.T) {
	h := newEntityGate(t, "tls:\n  options:\n    strict: {sniStrict: true}\n", mwFileB, "")
	odd := func(more ...any) map[string]any {
		return with(map[string]any{"name": "fresh", "originalName": "", "note": "__TM_x"}, more...)
	}
	h.refuses("taken", h.saveTLS(odd("name", "strict")), 409, "already exists")
	h.refuses("no name", h.saveTLS(odd("name", "")), 400, "name is required")
	h.refuses("unknown agent", h.saveTLS(odd("server", "nope")), 404, "Agent not found")
	if w := h.do("POST", "/api/tls-options", `{"name": "fresh", "originalName": "", "note": "__TM_x"}`, nil); w.Code != 200 {
		t.Errorf("a free name: %d %s", w.Code, w.Body)
	}
}

func TestUnknownAgentsNeverReachTheHost(t *testing.T) {
	calls := map[string]func(h *entityGate) *httptest.ResponseRecorder{
		"route save": func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/save", "serviceName", "fresh", "subdomain", "fresh.test", "targetIp", "10.0.0.1", "targetPort", "80", "agent_id", "a1")
		},
		"route edit": func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/save", "serviceName", "app", "subdomain", "moved.test", "targetIp", "10.0.0.1", "targetPort", "80", "isEdit", "true", "originalId", "app", "agent_id", " a1 ")
		},
		"route off": func(h *entityGate) *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/plain/toggle", `{"enable": false, "agent_id": " a1 "}`, nil)
		},
		"route on": func(h *entityGate) *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/plain/toggle", `{"enable": true, "agent_id": "a1"}`, nil)
		},
		"route delete": func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/delete/plain", "agent_id", " a1 ")
		},
		"middleware save": func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/save-middleware", "middlewareName", "fresh", "middlewareContent", "compress: {}", "agent_id", "a1")
		},
		"middleware delete": func(h *entityGate) *httptest.ResponseRecorder {
			return h.form("/delete-middleware/gzip", "agent_id", "a1", "force", "true")
		},
		"tls save": func(h *entityGate) *httptest.ResponseRecorder {
			return h.saveTLS(map[string]any{"name": "fresh", "server": "a1"})
		},
		"tls delete": func(h *entityGate) *httptest.ResponseRecorder {
			return h.do("DELETE", "/api/tls-options/strict?server=a1", "", nil)
		},
	}
	for name, call := range calls {
		for _, tc := range []struct {
			what, agents, config, text string
			code                       int
		}{
			{"none", "", "", "Agent not found", 404},
			{"unreadable list", "agents: [", "", "agents.yml could not be parsed", 409},
			{"config of v1", "", "x: &a 1\ny: *a\n", "Agent not found", 404},
			{"settings of v1", "", "", "Agent not found", 404},
		} {
			a := tc.config + "tls:\n  options:\n    strict: {sniStrict: true}\n" + mwFileA
			h := newEntityGate(t, a, mwFileB, map[bool]string{true: "disabled_routes: [1]\n"}[tc.what == "settings of v1"])
			if tc.agents != "" {
				os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte(tc.agents), 0o600)
			}
			before := h.files()
			h.refuses(name+", "+tc.what, call(h), tc.code, tc.text)
			if h.files() != before {
				t.Errorf("%s, %s: changed the Host", name, tc.what)
			}
		}
	}
}
