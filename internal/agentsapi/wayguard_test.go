package agentsapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritesThroughTheProxyKeepTheWayOpen(t *testing.T) {
	const kept = "http:\n  routers:\n    tm: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}\ntls: {options: {tm-compatible: {minVersion: VersionTLS12}, mtls: {}}}\n"
	files, wrote := map[string]string{}, 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var in struct{ Name, Content string }
		json.NewDecoder(r.Body).Decode(&in)
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/configs":
			files[in.Name], wrote = in.Content, wrote+1
			w.Write([]byte(`{"ok": true}`))
		case r.Method == "POST":
			files["b.yml"] = in.Content
			w.Write([]byte(`{"ok": true}`))
		case r.URL.Path == "/api/configs":
			list := []any{}
			for _, n := range []string{"a.yml", "b.yml"} {
				list = append(list, map[string]any{"name": n, "content": files[n]})
			}
			json.NewEncoder(w).Encode(map[string]any{"files": list, "single": false})
		default:
			w.Write([]byte(`{}`))
		}
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	note := func(on bool) {
		path := filepath.Join(r.dir, "manager.yml")
		raw, _ := os.ReadFile(path)
		text, _, _ := strings.Cut(string(raw), "managed_middlewares:")
		if on {
			text += "managed_middlewares: {\"agent_a1::pq::default\": {kind: post-quantum-only, keep: [tm]}}\n"
		}
		os.WriteFile(path, []byte(text), 0o600)
	}
	route := func(tls string) string {
		return "http:\n  routers:\n    new: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: " + tls + "}\n"
	}
	for name, tc := range map[string]struct {
		path, content, after string
		on                   bool
		code                 int
		told                 string
	}{
		"a file with a new route":   {"configs", route("{}"), "options: tm-compatible", true, 200, "got the TLS profile"},
		"the raw editor":            {"routes/new/raw", route("{}"), "options: tm-compatible", true, 200, "got the TLS profile"},
		"another profile":           {"configs", route("{options: mtls}"), "http: {}\n", true, 409, "way_closed"},
		"a backup is only warned":   {"restore/x.bak", route("{options: mtls}"), "options: mtls", true, 200, "warnings"},
		"no way is kept":            {"configs", route("{options: mtls}"), "options: mtls", false, 200, ""},
		"something else is changed": {"configs", "http: {services: {}}\n", "services", true, 200, ""},
	} {
		note(tc.on)
		files["a.yml"], files["b.yml"] = kept, "http: {}\n"
		body, _ := json.Marshal(map[string]any{"name": "b.yml", "content": tc.content})
		w := r.do("POST", "/api/agents/proxy/a1/"+tc.path, string(body))
		if w.Code != tc.code || !strings.Contains(files["b.yml"], tc.after) || files["a.yml"] != kept || tc.told != "" && !strings.Contains(w.Body.String(), tc.told) || tc.told == "" && strings.Contains(w.Body.String(), "warnings") {
			t.Errorf("%s: %d %s\n%s", name, w.Code, w.Body, files["b.yml"])
		}
	}
}
