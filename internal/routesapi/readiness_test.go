package routesapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

const readyFiles = "tls:\n  options:\n    strict: {minVersion: VersionTLS13, curvePreferences: [X25519MLKEM768]}\nhttp:\n  serversTransports:\n    old: {curvePreferences: [X25519]}\n"

func routersFor(proto string) []any {
	if proto != "http" {
		return []any{}
	}
	return []any{map[string]any{"name": "web@docker", "provider": "docker", "rule": "Host(`w.test`)", "entryPoints": []any{"websecure"}, "service": "s", "tls": map[string]any{"options": "strict@file"}},
		map[string]any{"name": "tv@file", "provider": "file", "rule": "Host(`w.test`)", "entryPoints": []any{"websecure"}, "service": "s", "tls": map[string]any{"options": "default"}}}
}

func TestReadinessOnHostAndAgent(t *testing.T) {
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			json.NewEncoder(w).Encode(map[string]any{"Version": "3.8.3"})
			return
		}
		json.NewEncoder(w).Encode(routersFor(strings.Split(r.URL.Path, "/")[2]))
	}))
	defer traefik.Close()
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/configs":
			json.NewEncoder(w).Encode(map[string]any{"files": []any{map[string]any{"name": "a.yml", "content": readyFiles}}, "single": false})
		case "/api/traefik/version":
			json.NewEncoder(w).Encode(map[string]any{"Version": "3.8.3"})
		case "/api/traefik/routers":
			json.NewEncoder(w).Encode(map[string]any{"http": routersFor("http"), "tcp": []any{}, "udp": []any{}})
		case "/api/static":
			json.NewEncoder(w).Encode(map[string]any{"content": "accessLog: {filters: {statusCodes: ['500']}}\n"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer agent.Close()
	host := newEntityGate(t, readyFiles, "http: {}\n", "")
	raw, _ := os.ReadFile(host.settings)
	os.WriteFile(host.settings, []byte(strings.Replace(string(raw), "http://127.0.0.1:1", traefik.URL, 1)), 0o600)
	os.WriteFile(host.dir+"/traefik.yml", []byte("accessLog: {filters: {statusCodes: ['500']}}\n"), 0o644)
	host.env["STATIC_CONFIG_PATH"] = host.dir + "/traefik.yml"
	far := &entityGate{helpGate: agentGate(t, map[string]string{"a1": agent.URL, "a2": "http://127.0.0.1:1"}), t: t}
	count := `{"known": true, "source": "log", "from": "2026-01-01T00:00:00Z", "to": "2026-01-02T00:00:00Z", "pq": 5, "classic": 2, "routers": [{"router": "tv@file", "entryPoint": "websecure", "classic": 2, "lastClassic": null}]}`
	asked := []string{}
	for name, h := range map[string]*entityGate{"": host, "a1": far} {
		h.api.PqCount = func(_ *gate.Call, server string) []byte { asked = append(asked, server); return []byte(count) }
		before := h.files()
		w := h.do("GET", "/api/readiness?server="+name, "", nil)
		var out struct {
			Result   string
			Reasons  []struct{ Code string }
			Profiles []struct {
				Name   string
				Routes struct{ List []string }
			}
			Conflicts []struct{ Host string }
			Classic   []struct{ Router string }
			Backends  []struct{ Name, State string }
			Clients   struct{ List []any }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%q: %d %s", name, w.Code, w.Body)
		}
		found := map[string]bool{}
		for _, r := range out.Reasons {
			found[r.Code] = true
		}
		if out.Result != "not_ready" || !found["classic"] || !found["conflict"] || !found["filtered"] || !found["short"] || out.Conflicts[0].Host != "w.test" || out.Classic[0].Router != "tv@file" ||
			len(out.Profiles) != 2 || out.Profiles[1].Name != "strict" || out.Profiles[1].Routes.List[0] != "web@docker" || out.Backends[0].Name != "old" || out.Backends[0].State != "classic" || len(out.Clients.List) == 0 {
			t.Errorf("%q: %s", name, w.Body)
		}
		if h.files() != before {
			t.Error("the check changed a file")
		}
	}
	if len(asked) != 2 {
		t.Errorf("counted %v", asked)
	}
	if w := far.do("GET", "/api/readiness?server=a2", "", nil); w.Code != 502 || !strings.Contains(w.Body.String(), "agent_unreachable") {
		t.Errorf("an agent out of reach: %d %s", w.Code, w.Body)
	}
	far.refuses("an unknown agent", far.do("GET", "/api/readiness?server=zz", "", nil), 404, "Agent not found")
	host.api.PqCount = func(*gate.Call, string) []byte { return nil }
	if w := host.do("GET", "/api/readiness", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"code":"count"`) {
		t.Errorf("without a count: %d %s", w.Code, w.Body)
	}
	for path, unknown := range map[string]bool{"/traefik.yml": false, "/empty.yml": true, "/none.yml": true, "/traefik.toml": false, "/broken.yml": true, "": true} {
		os.WriteFile(host.dir+"/empty.yml", []byte("\n"), 0o644)
		os.WriteFile(host.dir+"/traefik.toml", []byte("[accessLog.filters]\nstatusCodes = [\"500\"]\n"), 0o644)
		os.WriteFile(host.dir+"/broken.yml", []byte("accessLog: ["), 0o644)
		if host.env["STATIC_CONFIG_PATH"] = ""; path != "" {
			host.env["STATIC_CONFIG_PATH"] = host.dir + path
		}
		if w := host.do("GET", "/api/readiness", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), `"code":"static"`) != unknown {
			t.Errorf("static config %q: %d %s", path, w.Code, w.Body)
		}
	}
	for _, key := range []string{"", "wrong"} {
		if mine, theirs := host.do("GET", "/api/readiness", "", map[string]string{"X-Api-Key": key}), host.do("GET", "/api/tls-options", "", map[string]string{"X-Api-Key": key}); mine.Code != theirs.Code || mine.Code == 200 {
			t.Errorf("key %q: %d, profiles answer %d", key, mine.Code, theirs.Code)
		}
	}
}
