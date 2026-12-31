package routesapi

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const twinLive = "http:\n  routers:\n    app: {rule: Host(`a`), service: app}\n  services:\n    app: {loadBalancer: {servers: [{url: 'http://a'}]}}\n"

func twinSaved(key, proto string) string {
	return "disabled_routes:\n  " + key + ": {" + proto + "router: {rule: HostSNI(`*`), service: kept-service}, service: {loadBalancer: {servers: [{address: 'kept:1'}]}}, configFile: dynamic.yml}\n"
}

func TestSwitchingOffKeepsTheSavedCopyOfAnotherProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, saved string
		status      int
		texts       []string
	}{
		{"tcp", "protocol: tcp, ", 409, []string{"app was not switched off", "disabled TCP route", "this HTTP route"}},
		{"udp", "protocol: udp, ", 409, []string{"disabled UDP route", "this HTTP route"}},
		{"same protocol", "protocol: http, ", 409, []string{"app was not switched off", "disabled HTTP route", "this HTTP route"}},
		{"no protocol means http", "", 409, []string{"disabled HTTP route", "this HTTP route"}},
	} {
		check := func(side string, w *httptest.ResponseRecorder, changed bool, manager string) {
			t.Helper()
			if w.Code != tc.status {
				t.Errorf("%s, %s: %d %s", side, tc.name, w.Code, w.Body)
			}
			for _, text := range tc.texts {
				if !strings.Contains(w.Body.String(), text) {
					t.Errorf("%s, %s: %q is not in %s", side, tc.name, text, w.Body)
				}
			}
			if refused := tc.status == 409; changed == refused || strings.Contains(manager, "kept-service") != refused {
				t.Errorf("%s, %s: file changed %v, manager.yml\n%s", side, tc.name, changed, manager)
			}
		}
		h := newEntityGate(t, twinLive, mwFileB, twinSaved("dynamic.yml::app", tc.saved))
		before := h.files()
		w := h.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": false}`, nil)
		check("host", w, h.files() != before, h.manager())

		f := newFileAgent(t, false, "dynamic.yml", twinLive)
		a := agentGate(t, map[string]string{"a1": f.srv.URL})
		text, _ := readSettings(a.settings)
		os.WriteFile(a.settings, []byte(string(text)+twinSaved("agent_a1::dynamic.yml::app", tc.saved)), 0o600)
		w = a.do("POST", "/api/routes/dynamic.yml::app/toggle", `{"enable": false, "agent_id": "a1"}`, nil)
		text, _ = readSettings(a.settings)
		check("agent", w, len(f.posts) != 0, string(text))
	}
}
