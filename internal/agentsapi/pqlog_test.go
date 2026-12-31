package agentsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTheCountOfAnOldAgentUsesItsLastLines(t *testing.T) {
	const line = `{"RequestScheme":"https","RouterName":"web@file","TLSCurve":"X25519MLKEM768","entryPointName":"websecure"}`
	answers, asked := map[string]any{}, ""
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/traefik/logs" {
			asked = r.URL.RawQuery
		}
		body, there := answers[r.URL.Path]
		if !there {
			w.WriteHeader(404)
			body = map[string]any{"error": "not found"}
		}
		json.NewEncoder(w).Encode(body)
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	count := func(query string) (int, map[string]any) {
		w := r.do("GET", "/api/agents/proxy/a1/logs/pq"+query, "")
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []string{line, line, "x"}}
	if code, got := count(""); code != 200 || got["pq"] != 2.0 || got["broken"] != 1.0 || got["source"] != "lines" || got["whole"] != false || asked != "lines=1000" {
		t.Errorf("%d %v, asked %s", code, got, asked)
	}
	if count("?lines=200"); asked != "lines=200" {
		t.Errorf("asked %s", asked)
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []string{`{"RequestScheme":"https"}`}}
	answers["/api/traefik/version"] = map[string]any{"Version": "3.7.16"}
	if _, got := count(""); got["reason"] != "too_old" || got["version"] != "3.7.16" {
		t.Errorf("%v", got)
	}
	answers["/api/traefik/logs"] = map[string]any{"lines": []any{}, "error": "ACCESS_LOG_PATH not configured", "code": "access_log_missing"}
	if _, got := count(""); got["reason"] != "no_path" || got["known"] != false {
		t.Errorf("%v", got)
	}
	answers["/api/logs/pq"] = map[string]any{"ok": true, "source": "log", "pq": 7}
	if _, got := count(""); got["pq"] != 7.0 || got["source"] != "log" {
		t.Errorf("a new agent counts itself: %v", got)
	}
}
