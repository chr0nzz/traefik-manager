package routesapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type pqAgent struct {
	mu     sync.Mutex
	names  []string
	files  map[string]string
	posts  []string
	refuse string
	tr     *pqTraefik
	srv    *httptest.Server
}

func (f *pqAgent) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/configs" && r.Method == "GET":
		list := []any{}
		for _, n := range f.names {
			list = append(list, map[string]any{"name": n, "content": f.files[n]})
		}
		json.NewEncoder(w).Encode(map[string]any{"files": list, "single": false})
	case r.URL.Path == "/api/configs":
		var in struct{ Name, Content string }
		json.NewDecoder(r.Body).Decode(&in)
		f.posts = append(f.posts, in.Name)
		if in.Name == f.refuse {
			w.WriteHeader(500)
			w.Write([]byte(`{"error":"disk full"}`))
			return
		}
		f.files[in.Name] = in.Content
		w.Write([]byte(`{"ok": true}`))
	case r.URL.Path == "/api/static":
		w.WriteHeader(404)
	default:
		f.tr.serve(w, r)
	}
}

func pqAgentGate(t *testing.T) (*entityGate, *pqAgent) {
	f := &pqAgent{names: []string{"a.yml", "b.yml"}, files: map[string]string{"a.yml": pqFileA, "b.yml": pqFileB}, tr: newPQTraefik(t)}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	h := newHelpGate(t, "self_route: {domain: tm.test}\n", nil)
	os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte("agents:\n- {id: a1, name: one, url: '"+f.srv.URL+"', api_key: k}\n- {id: a2, name: two, url: 'http://127.0.0.1:1', api_key: k}\n"), 0o600)
	h.api.Reach = &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
	h.api.PqCount = func(*gate.Call, string) []byte { return nil }
	return &entityGate{helpGate: h, t: t}, f
}

func TestStrictSwitchOnAnAgent(t *testing.T) {
	h, f := pqAgentGate(t)
	_, seen, raw := h.pq("GET", "?server=a1", nil)
	if !seen.Offer || seen.File != "b.yml" || seen.Own.State != "keep" || seen.Result != "cannot_tell" {
		t.Fatalf("%s", raw)
	}
	on := map[string]any{"server": "a1", "on": true, "seen": seen.Seen, "accept": "cannot_tell"}
	f.refuse = "a.yml"
	if code, _, raw := h.pq("POST", "", on); code != 500 || f.files["a.yml"] != pqFileA || f.files["b.yml"] != pqFileB || len(f.posts) != 1 || strings.Contains(h.manager(), "post-quantum-only") {
		t.Fatalf("the first write failed: %d %s %v", code, raw, f.posts)
	}
	f.refuse, f.posts = "b.yml", nil
	if code, _, raw := h.pq("POST", "", on); code != 500 || !strings.Contains(raw, "b.yml") || f.files["b.yml"] != pqFileB || !strings.Contains(f.files["a.yml"], "tm-compatible") || strings.Contains(f.files["a.yml"], "VersionTLS13") {
		t.Fatalf("the second write failed: %d %s\n%s", code, raw, f.files["a.yml"])
	}
	f.refuse = ""
	_, seen, raw = h.pq("GET", "?server=a1", nil)
	if seen.State != "off" || !strings.Contains(raw, `"remains":true`) || !seen.Offer {
		t.Fatalf("after half a change: %s", raw)
	}
	if code, done, raw := h.pq("POST", "", map[string]any{"server": "a1", "on": true, "seen": seen.Seen, "accept": "cannot_tell"}); code != 200 || len(done.Kept) != 1 {
		t.Fatalf("again: %d %s", code, raw)
	}
	if !strings.Contains(f.files["b.yml"], "VersionTLS13") || !strings.Contains(f.files["b.yml"], "sniStrict: true  # keep") {
		t.Errorf("%s", f.files["b.yml"])
	}
	f.posts, f.refuse = nil, "a.yml"
	if code, _, raw := h.pq("POST", "", map[string]any{"server": "a1", "on": false}); code != 500 || strings.Contains(f.files["b.yml"], "VersionTLS13") || !strings.Contains(h.manager(), "post-quantum-only") {
		t.Fatalf("half a way back: %d %s", code, raw)
	}
	f.refuse = ""
	if code, _, raw := h.pq("POST", "", map[string]any{"server": "a1", "on": false}); code != 200 || strings.Contains(f.files["a.yml"], "tm-compatible") || strings.Contains(h.manager(), "post-quantum-only") {
		t.Fatalf("the rest of the way back: %d %s\n%s", code, raw, f.files["a.yml"])
	}
	if squeezed(f.files["a.yml"]) != squeezed(pqFileA) {
		t.Errorf("%s", f.files["a.yml"])
	}
}

func TestStrictSwitchOnAnAgentNobodyReaches(t *testing.T) {
	h, _ := pqAgentGate(t)
	for server, want := range map[string]int{"a2": 502, "zz": 404} {
		if w := h.call("GET", "/api/post-quantum-only?server="+server, nil); w.Code != want {
			t.Errorf("%s: %d %s", server, w.Code, w.Body)
		}
		for _, on := range []bool{true, false} {
			if w := h.call("POST", "/api/post-quantum-only", map[string]any{"server": server, "on": on, "seen": "x"}); w.Code != want {
				t.Errorf("%s on %v: %d %s", server, on, w.Code, w.Body)
			}
		}
	}
}
