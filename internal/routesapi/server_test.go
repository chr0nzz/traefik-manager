package routesapi

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const serverFile = "http:\n  routers:\n    app: {rule: Host(`a`), service: s, middlewares: [m]}\n    keep: {rule: Host(`k`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n    lone: {loadBalancer: {servers: [{url: 'http://l'}]}}\n  middlewares:\n    m: {compress: {}}\n    spare: {compress: {}}\n"

func TestServerMeansTheAgentInEveryEdit(t *testing.T) {
	saved := "serviceName=fresh&protocol=http&subdomain=fresh.test&targetIp=10.0.0.1&targetPort=80"
	for name, edit := range map[string]func(h *helpGate, named string) *httptest.ResponseRecorder{
		"toggle": func(h *helpGate, named string) *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/app/toggle", `{"enable": false`+jsonFields(named)+`}`, nil)
		},
		"delete": func(h *helpGate, named string) *httptest.ResponseRecorder { return h.doForm("/delete/app", named) },
		"save":   func(h *helpGate, named string) *httptest.ResponseRecorder { return h.doForm("/save", saved+"&"+named) },
		"save middleware": func(h *helpGate, named string) *httptest.ResponseRecorder {
			return h.doForm("/save-middleware", "middlewareName=new&middlewareContent=compress: {}&"+named)
		},
		"delete middleware": func(h *helpGate, named string) *httptest.ResponseRecorder {
			return h.doForm("/delete-middleware/spare", named)
		},
		"save service": func(h *helpGate, named string) *httptest.ResponseRecorder {
			return h.do("POST", "/api/services", `{"name": "new", "type": "loadBalancer", "children": [{"address": "a:1"}]`+jsonFields(named)+`}`, nil)
		},
		"delete service": func(h *helpGate, named string) *httptest.ResponseRecorder {
			return h.do("DELETE", "/api/services/lone?"+named, "", nil)
		},
	} {
		for named, want := range map[string]int{"server=a1": 200, "agent_id=a1&server=a1": 200, "agent_id=a1&server=a2": 400, "server=zz": 404} {
			f := newFileAgent(t, false, "dynamic.yml", serverFile)
			h := agentGate(t, map[string]string{"a1": f.srv.URL, "a2": f.srv.URL})
			os.WriteFile(h.cfg, []byte(serverFile), 0o644)
			w := edit(h, named)
			host, _ := os.ReadFile(h.cfg)
			if w.Code != want || string(host) != serverFile || (want == 200) != (len(f.posts) == 1) {
				t.Errorf("%s with %s: %d %s, Host changed %v, %d writes on the agent", name, named, w.Code, w.Body, string(host) != serverFile, len(f.posts))
			}
		}
	}
}

func jsonFields(named string) (out string) {
	for _, pair := range strings.Split(named, "&") {
		key, value, _ := strings.Cut(pair, "=")
		out += `, "` + key + `": "` + value + `"`
	}
	return out
}

func TestARawSaveForAnAgentNeverEditsTheHost(t *testing.T) {
	content := `"http:\n  routers:\n    app: {rule: Host(` + "`b`" + `), service: s, middlewares: [m]}\n"`
	for more, want := range map[string]int{`, "server": "a1"`: 400, `, "agent_id": "a1"`: 400, `, "server": 5`: 400, `, "server": "", "agent_id": null`: 200, "": 200} {
		h := agentGate(t, map[string]string{"a1": "http://127.0.0.1:1"})
		os.WriteFile(h.cfg, []byte(serverFile), 0o644)
		w := h.do("POST", "/api/routes/app/raw", `{"content": `+content+more+`}`, nil)
		if now, _ := os.ReadFile(h.cfg); w.Code != want || (string(now) == serverFile) != (want == 400) {
			t.Errorf("%s: %d %s", more, w.Code, w.Body)
		}
	}
}
