package agentsapi

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNoRedirectOfAnAgentIsFollowed(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		var asked, stolen atomic.Int32
		thief := echoAgent(t, func(w http.ResponseWriter, _ *http.Request) { stolen.Add(1); okAnswer(w) })
		r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
			asked.Add(1)
			w.Header().Set("X-Custom", "no")
			http.Redirect(w, req, thief+"/moved", status)
		}))
		for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH"} {
			w := r.do(method, "/api/agents/proxy/a1/traefik/overview", "")
			if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "final URL") {
				t.Errorf("%s with %d: %d %s", method, status, w.Code, w.Body)
			}
			if w.Header().Get("Location") != "" || w.Header().Get("X-Custom") != "" || strings.Contains(w.Body.String(), "moved") {
				t.Errorf("%s with %d shows the redirect: %v %s", method, status, w.Header(), w.Body)
			}
		}
		if w := r.do("GET", "/api/agents/a1/health", ""); !strings.Contains(w.Body.String(), "final URL") {
			t.Errorf("health with %d: %s", status, w.Body)
		}
		if asked.Load() < 6 || stolen.Load() != 0 {
			t.Errorf("%d: %d asked, %d followed", status, asked.Load(), stolen.Load())
		}
	}
}
