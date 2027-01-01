package routesapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type pqAgent struct {
	mu     sync.Mutex
	names  []string
	files  map[string]string
	posts  []string
	refuse string
	silent string
	down   bool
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
		if in.Name == f.silent {
			panic(http.ErrAbortHandler)
		}
		w.Write([]byte(`{"ok": true}`))
	case f.down && strings.HasPrefix(r.URL.Path, "/api/traefik/"):
		w.WriteHeader(502)
		w.Write([]byte(`{"error": "traefik unavailable"}`))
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

func TestEveryStepOnAnAgent(t *testing.T) {
	h, f := pqAgentGate(t)
	f.tr.routers = map[string][]any{"http": {liveRouter("tm@file", "Host(`tm.test`)", ""), liveRouter("mtls@file", "Host(`m.test`)", "clients@file")}}
	now := time.Now()
	h.api.Now = func() time.Time { return now }
	f.files["b.yml"] = strings.Replace(pqFileB, "tls:\n", "http: {routers: {n: {rule: \"Host(`n.test`)\", service: s, tls: {}}}}\ntls:\n", 1)
	f.tr.routers["http"] = append(f.tr.routers["http"], liveRouter("n@file", "Host(`n.test`)", ""))
	before := f.files["b.yml"]
	server := []any{"server", "a1", "lockout", true, "anyway", true}
	open := []any{"n@file"}
	_, card, raw := h.pq("GET", "?server=a1", nil)
	if !card.Offer || card.Tm.State != "keep" || card.row("n@file").State != "default" {
		t.Fatalf("%s", raw)
	}
	_, look, _ := h.step("look", open, server...)
	f.refuse = "a.yml"
	if code, _, raw := h.step("prepare", open, append([]any{"seen", look.Seen}, server...)...); code != 500 || f.files["a.yml"] != pqFileA || strings.Contains(h.manager(), "post-quantum-only") {
		t.Fatalf("the write failed: %d %s", code, raw)
	}
	f.refuse, f.silent = "", "b.yml"
	if code, _, raw := h.step("prepare", open, append([]any{"seen", look.Seen}, server...)...); code != 500 || !strings.Contains(f.files["a.yml"], "tm-compatible") {
		t.Fatalf("the write arrived, its answer did not: %d %s", code, raw)
	}
	f.silent = ""
	h.must("prepare", open, server...)
	f.tr.kept()
	f.tr.profile("n@file", "tm-compatible@file")
	prepared := f.files["b.yml"]
	h.must("on", open, server...)
	if !strings.Contains(f.files["b.yml"], "VersionTLS13") || !strings.Contains(f.files["b.yml"], "sniStrict: true  # keep") {
		t.Errorf("%s", f.files["b.yml"])
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { h.api.WatchPQ(ctx, h.g); close(over) }()
	time.Sleep(1500 * time.Millisecond)
	if !strings.Contains(f.files["b.yml"], "VersionTLS13") {
		t.Error("it went back before the time was over")
	}
	stop()
	<-over
	h.api.Now = func() time.Time { return now.Add(2 * time.Minute) }
	f.refuse = "b.yml"
	ctx, stop = context.WithCancel(context.Background())
	over = make(chan struct{})
	go func() { h.api.WatchPQ(ctx, h.g); close(over) }()
	wait := func(what string, yes func() bool) {
		for i := 0; i < 50 && !yes(); i++ {
			time.Sleep(200 * time.Millisecond)
		}
		if !yes() {
			t.Errorf("%s\n%s\n%s", what, f.files["b.yml"], h.manager())
		}
	}
	time.Sleep(1500 * time.Millisecond)
	if _, card, raw := h.pq("GET", "?server=a1", nil); !card.Late || card.State != "on" {
		t.Errorf("the agent does not take it: the card says so: %s", raw)
	}
	stop()
	<-over
	f.mu.Lock()
	f.refuse = ""
	f.mu.Unlock()
	ctx, stop = context.WithCancel(context.Background())
	go h.api.WatchPQ(ctx, h.g)
	wait("it goes back by itself", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.files["b.yml"] == prepared })
	stop()
	time.Sleep(300 * time.Millisecond)
	if _, card, raw := h.pq("GET", "?server=a1", nil); card.Went != "auto" || card.State != "off" || card.Left != 0 {
		t.Errorf("%s", raw)
	}
	h.must("unkeep", nil, server...)
	if squeezed(f.files["a.yml"]) != squeezed(pqFileA) || squeezed(f.files["b.yml"]) != squeezed(before) || strings.Contains(h.manager(), "post-quantum-only") {
		t.Errorf("%s\n%s", f.files["a.yml"], f.files["b.yml"])
	}
}

func TestStrictSwitchOnAnAgentNobodyReaches(t *testing.T) {
	h, _ := pqAgentGate(t)
	for server, want := range map[string]int{"a2": 502, "zz": 404} {
		if w := h.call("GET", "/api/post-quantum-only?server="+server, nil); w.Code != want {
			t.Errorf("%s: %d %s", server, w.Code, w.Body)
		}
		for _, do := range []string{"look", "prepare", "on", "confirm", "back", "off", "unkeep"} {
			if w := h.call("POST", "/api/post-quantum-only", map[string]any{"server": server, "do": do, "seen": "x"}); w.Code != want {
				t.Errorf("%s %s: %d %s", server, do, w.Code, w.Body)
			}
		}
	}
}

func TestAnAgentWithoutTraefikIsNotAnAgentWithoutRoutes(t *testing.T) {
	h, f := pqAgentGate(t)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, append(raw, []byte(guardNote)...), 0o600)
	f.files["a.yml"], f.files["b.yml"] = guardFile, "http: {}\n"
	for _, down := range []bool{true, false} {
		f.down = down
		form := guardForm("b.test", "")
		form.Set("agent_id", "a1")
		w := h.do("POST", "/save", form.Encode(), formHeaders)
		if w.Code != 200 || strings.Contains(w.Body.String(), "did not say which routes") != down {
			t.Errorf("down %v: %d %s", down, w.Code, w.Body)
		}
		if w := h.call("GET", "/api/readiness?server=a1", nil); strings.Contains(w.Body.String(), `"code":"routers"`) != down {
			t.Errorf("the check, down %v: %s", down, w.Body)
		}
	}
}

func TestARenameOnAnAgentIsNoted(t *testing.T) {
	h, f := pqAgentGate(t)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, append(raw, []byte(guardNote)...), 0o600)
	f.files["a.yml"], f.files["b.yml"] = guardFile, "http: {}\n"
	noted := func() string {
		_, row, _ := strings.Cut(h.manager(), "agent_a1::pq::default")
		return row
	}
	form := rename(guardForm("tm.test", "tm-compatible"), "tm", "tmx")
	form.Set("agent_id", "a1")
	form.Set("configFile", "a.yml")
	f.refuse = "a.yml"
	if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code == 200 || strings.Contains(noted(), "tmx") {
		t.Fatalf("the write failed: %d %s\n%s", w.Code, w.Body, noted())
	}
	f.refuse = ""
	if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code != 200 || !strings.Contains(noted(), "tmx") {
		t.Fatalf("%d %s\n%s", w.Code, w.Body, noted())
	}
	host, _, _ := strings.Cut(h.manager(), "agent_a1::pq::default")
	if strings.Contains(host, "tmx") {
		t.Errorf("the note of the Host was changed: %s", host)
	}
}
