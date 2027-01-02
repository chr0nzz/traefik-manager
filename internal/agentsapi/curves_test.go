package agentsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/staticedit"
)

func TestSavesThroughTheProxyCheckCurves(t *testing.T) {
	const has, wants = "tls: {options: {x: {curvePreferences: [SecP256r1MLKEM768]}}}\n", "tls: {options: {x: {curvePreferences: [SecP256r1MLKEM768, MLKEM1024]}}}\n"
	version, posts := "3.5.6", 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST":
			posts++
			w.Write([]byte(`{"ok": true}`))
		case r.URL.Path == "/api/traefik/version" && version == "":
			w.WriteHeader(502)
			w.Write([]byte(`{}`))
		case r.URL.Path == "/api/traefik/version":
			json.NewEncoder(w).Encode(map[string]any{"Version": version})
		case r.URL.Path == "/api/configs":
			json.NewEncoder(w).Encode(map[string]any{"files": []any{map[string]any{"name": "routes.yml", "content": has}}, "single": false})
		default:
			json.NewEncoder(w).Encode(map[string]any{"content": has, "proto": "http"})
		}
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	r.api.StaticWarnings = staticedit.Warnings
	for path, more := range map[string]map[string]any{"static": {}, "configs": {"name": "routes.yml"}, "routes/web/raw": {}} {
		send := func(content string) *httptest.ResponseRecorder {
			body := map[string]any{"content": content}
			for k, v := range more {
				body[k] = v
			}
			raw, _ := json.Marshal(body)
			return r.do("POST", "/api/agents/proxy/a1/"+path, string(raw))
		}
		version, posts = "3.5.6", 0
		if w := send(wants); w.Code != 400 || !strings.Contains(w.Body.String(), "Traefik 3.5.6 does not accept MLKEM1024") || posts != 0 {
			t.Errorf("%s: %d %s, sent %d", path, w.Code, w.Body, posts)
		}
		if w := send(has + "y: 1\n"); w.Code != 200 || posts != 1 {
			t.Errorf("%s, an unrelated edit: %d %s", path, w.Code, w.Body)
		}
		version = ""
		if w := send(wants); w.Code != 200 || !strings.Contains(w.Body.String(), "whether it accepts MLKEM1024") || posts != 2 {
			t.Errorf("%s, unknown version: %d %s", path, w.Code, w.Body)
		}
	}
}
