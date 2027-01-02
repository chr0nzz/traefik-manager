package agentsapi

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestAnAgentWithAnOpenQuestionStays(t *testing.T) {
	up, keys := true, 0
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "" {
			keys++
		}
		if !up {
			w.WriteHeader(502)
		}
	}))
	defer agent.Close()
	r := newRig(t, agent.URL)
	wait := func(until int64) {
		r.api.Settings.Modify(func(yamlrt.Map) settings.Changes {
			return settings.Changes{{Key: "managed_middlewares", Value: yamlrt.Map{{Key: "agent_a1::pq::default", Value: yamlrt.Map{{Key: "kind", Value: "post-quantum-only"}, {Key: "until", Value: until}}}}}}
		})
	}
	wait(time.Now().Unix() + 40)
	for body, force := range map[string]bool{"": false, `{"force":true}`: false} {
		if w := r.do("DELETE", "/api/agents/a1", body); w.Code != 409 || !strings.Contains(w.Body.String(), "pq_waiting") || !strings.Contains(w.Body.String(), fmt.Sprintf(`"may_force":%v`, force)) {
			t.Errorf("%q: %d %s", body, w.Code, w.Body)
		}
	}
	up = false
	if w := r.do("DELETE", "/api/agents/a1", ""); w.Code != 409 || !strings.Contains(w.Body.String(), `"may_force":true`) || !strings.Contains(w.Body.String(), "cannot take the change back") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if list, _ := r.api.Agents.Load(); len(list) != 1 || keys != 0 {
		t.Errorf("%d agents, the key was sent %d times", len(list), keys)
	}
	if w := r.do("DELETE", "/api/agents/a1", `{"force":true}`); w.Code == 409 {
		t.Errorf("out of reach and accepted: %d %s", w.Code, w.Body)
	}
	up = true
	r = newRig(t, agent.URL)
	if w := r.do("DELETE", "/api/agents/a1", ""); w.Code == 409 {
		t.Errorf("no question is open: %s", w.Body)
	}
}

func TestARefusedLinkIsOutOfReachForTheRemoval(t *testing.T) {
	l, r := newLinkAgent(t)
	r.api.judgeLinks(t.Context(), nil, nil)
	r.api.Settings.Modify(func(yamlrt.Map) settings.Changes {
		return settings.Changes{{Key: "managed_middlewares", Value: yamlrt.Map{{Key: "agent_a1::pq::default", Value: yamlrt.Map{{Key: "kind", Value: "post-quantum-only"}, {Key: "until", Value: time.Now().Unix() + 40}}}}}}
	})
	if w := r.do("DELETE", "/api/agents/a1", ""); w.Code != 409 || !strings.Contains(w.Body.String(), `"may_force":false`) {
		t.Errorf("a good link: %d %s", w.Code, w.Body)
	}
	l.offers("2.0.0", tls.X25519)
	l.srv.CloseClientConnections()
	r.api.Reach.Getter.(*reach.HTTPGetter).Client.CloseIdleConnections()
	if w := r.do("DELETE", "/api/agents/a1", ""); w.Code != 409 || !strings.Contains(w.Body.String(), `"may_force":true`) {
		t.Errorf("a refused link: %d %s", w.Code, w.Body)
	}
	if w := r.do("DELETE", "/api/agents/a1", `{"force":true}`); w.Code == 409 || l.took() != "" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}
