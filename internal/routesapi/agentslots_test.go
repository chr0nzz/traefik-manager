package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const agentRouter = "http:\n  routers:\n    r0: {rule: Host(`a`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://a'}]}}\n"

type fakeAgent struct {
	srv      *httptest.Server
	content  string
	raw      []byte
	wait     time.Duration
	inFlight atomic.Int32
	most     atomic.Int32
	gets     atomic.Int32
	posts    atomic.Int32
	done     chan struct{}
}

func newFakeAgent(t *testing.T, content string, wait time.Duration) *fakeAgent {
	f := &fakeAgent{content: content, wait: wait, done: make(chan struct{})}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			f.posts.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"ok": true}`))
			return
		}
		f.gets.Add(1)
		n := f.inFlight.Add(1)
		defer f.inFlight.Add(-1)
		for {
			m := f.most.Load()
			if n <= m || f.most.CompareAndSwap(m, n) {
				break
			}
		}
		select {
		case <-time.After(f.wait):
		case <-f.done:
			return
		}
		body, _ := json.Marshal(map[string]any{"files": []any{map[string]any{"name": "dynamic.yml", "content": f.content}}})
		if f.raw != nil {
			body = f.raw
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	t.Cleanup(func() {
		close(f.done)
		f.srv.Close()
	})
	return f
}

func agentGate(t *testing.T, agents map[string]string) *helpGate {
	h := newHelpGate(t, "", nil)
	var b strings.Builder
	b.WriteString("agents:\n")
	for id, u := range agents {
		fmt.Fprintf(&b, "- {id: %s, name: %s, url: '%s'}\n", id, id, u)
	}
	if err := os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	h.api.Reach = &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
	return h
}

func toggleAgent(h *helpGate, id string) *httptest.ResponseRecorder {
	return h.do("POST", "/api/routes/r0/toggle", `{"agent_id": "`+id+`", "enable": false}`, nil)
}

func TestEditLoadsShareProcessSlots(t *testing.T) {
	f := newFakeAgent(t, "", 300*time.Millisecond)
	agents := map[string]string{}
	for i := range 6 {
		agents[fmt.Sprintf("a%d", i)] = f.srv.URL
	}
	h := agentGate(t, agents)
	var wg sync.WaitGroup
	for id := range agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			toggleAgent(h, id)
		}()
	}
	wg.Wait()
	if f.gets.Load() != 6 {
		t.Fatalf("%d agent loads, want 6", f.gets.Load())
	}
	if m := f.most.Load(); m > 2 {
		t.Fatalf("%d edit loads at once across agents, limit 2", m)
	}
}
