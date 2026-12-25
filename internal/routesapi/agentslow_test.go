package routesapi

import (
	"strings"
	"testing"
	"time"
)

func TestSlowAgentAnswersLikeV1(t *testing.T) {
	cases := []struct {
		name  string
		wait  time.Duration
		goOwn bool
	}{
		{"7s", 7 * time.Second, true},
		{"16s", 16 * time.Second, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeAgent(t, agentRouter, tc.wait)
			h := agentGate(t, map[string]string{"a1": f.srv.URL})
			w := h.do("GET", "/api/manager/router-names?server=a1", "", nil)
			if tc.goOwn && (w.Code != 200 || f.gets.Load() != 1) {
				t.Fatalf("answer after %s: status %d, gets %d, body %s", tc.wait, w.Code, f.gets.Load(), w.Body.String())
			}
			if !tc.goOwn && (w.Code != 502 || !strings.Contains(w.Body.String(), "timed out") || f.posts.Load() != 0) {
				t.Fatalf("answer after %s: status %d, posts %d", tc.wait, w.Code, f.posts.Load())
			}
		})
	}
}
