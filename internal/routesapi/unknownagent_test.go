package routesapi

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func TestUnknownAgentIsRefusedWithoutALock(t *testing.T) {
	h := agentGate(t, map[string]string{"a1": "http://127.0.0.1:1"})
	unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
	if !ok {
		t.Fatal("local lock")
	}
	defer unlock()
	before, _ := os.ReadFile(h.cfg)
	for name, send := range map[string]func() *httptest.ResponseRecorder{
		"toggle": func() *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/base/toggle", `{"agent_id": "zz", "enable": false}`, nil)
		},
		"delete": func() *httptest.ResponseRecorder { return h.doForm("/delete/base", "agent_id=zz") },
	} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- send() }()
		select {
		case w := <-done:
			if w.Code != 404 || !strings.Contains(w.Body.String(), "Agent not found") {
				t.Errorf("%s: %d %s", name, w.Code, w.Body)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s waits for the lock", name)
		}
	}
	if after, _ := os.ReadFile(h.cfg); string(after) != string(before) {
		t.Errorf("Host changed %v", string(after) != string(before))
	}
}

func TestAgentThatGoesDuringTheWaitIsRefused(t *testing.T) {
	for _, tc := range []struct{ name, id, scope, from, to string }{
		{"goes", "a1", "config:agent:a1", "id: a1", "id: gone"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAgent(t, agentRouter, 0)
			h := agentGate(t, map[string]string{"a1": f.srv.URL})
			before, _ := os.ReadFile(h.cfg)
			unlock, ok := fileio.StrictEditLock(h.settings, tc.scope)
			if !ok {
				t.Fatal("lock")
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				done <- h.do("POST", "/api/routes/base/toggle", `{"agent_id": "`+tc.id+`", "enable": false}`, nil)
			}()
			time.Sleep(300 * time.Millisecond)
			agents := filepath.Join(h.dir, "agents.yml")
			text, _ := os.ReadFile(agents)
			changed := strings.Replace(string(text), tc.from, tc.to, 1)
			if changed == string(text) {
				unlock()
				t.Fatalf("agents.yml has no %q: %s", tc.from, text)
			}
			os.WriteFile(agents, []byte(changed), 0o600)
			unlock()
			w := <-done
			after, _ := os.ReadFile(h.cfg)
			if w.Code != 404 || string(after) != string(before) {
				t.Fatalf("answered %d %s with the locks of the other case, file changed %v", w.Code, w.Body, string(after) != string(before))
			}
			if n := f.gets.Load(); n != 0 {
				t.Fatalf("the agent was read %d times with the locks of the other case", n)
			}
			for _, scope := range []string{"config:local", "config:agent:" + tc.id} {
				if free, ok := fileio.StrictEditLock(h.settings, scope); ok {
					free()
				}
			}
		})
	}
}

func TestAgentThatGoesDuringAnEditNeverMeansTheHost(t *testing.T) {
	for name, edit := range map[string]func(*helpGate) *httptest.ResponseRecorder{
		"save": func(h *helpGate) *httptest.ResponseRecorder {
			return h.doForm("/save", "serviceName=fresh&subdomain=fresh.test&targetIp=10.0.0.1&targetPort=80&agent_id=a1")
		},
		"toggle": func(h *helpGate) *httptest.ResponseRecorder {
			return h.do("POST", "/api/routes/app/toggle", `{"agent_id": "a1", "enable": false}`, nil)
		},
		"delete": func(h *helpGate) *httptest.ResponseRecorder {
			return h.doForm("/delete/app", "agent_id=a1")
		},
	} {
		t.Run(name, func(t *testing.T) { agentGoesDuring(t, edit) })
	}
}

func agentGoesDuring(t *testing.T, edit func(*helpGate) *httptest.ResponseRecorder) {
	refused, saved := 0, 0
	for at := 1; saved == 0; at++ {
		if at > 200 {
			t.Fatal("the agent is always gone")
		}
		f := newFileAgent(t, false, "dynamic.yml", twinLive)
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		os.WriteFile(h.cfg, []byte(twinLive), 0o600)
		before, _ := os.ReadFile(h.cfg)
		env, calls := h.api.Settings.Env, 0
		gone := false
		h.api.Settings.Env = func(name string) (string, bool) {
			if name == "TRAEFIK_API_URL" {
				if calls++; calls == at {
					gone = true
					os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte("agents: []\n"), 0o600)
				}
			}
			return env(name)
		}
		w := edit(h)
		if after, _ := os.ReadFile(h.cfg); string(after) != string(before) {
			t.Fatalf("read %d: the Host was edited: %d %s", at, w.Code, w.Body)
		}
		switch {
		case w.Code == 404 || w.Code == 503:
			refused++
		case w.Code == 200 && !gone:
			saved++
		case w.Code != 200:
			t.Errorf("read %d: %d %s", at, w.Code, w.Body)
		}
	}
	if refused == 0 {
		t.Error("the agent never went in time")
	}
	t.Logf("%d refused", refused)
}
