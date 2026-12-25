package routesapi

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

func TestADisabledLocalRouteNamedLikeAnAgentIsListed(t *testing.T) {
	snap := "{protocol: http, router: {rule: Host(`a`), service: s}, service: {}, configFile: ''}"
	for key, listed := range map[string]bool{"agent_x": true, "agent_f.yml::agent_x": true, "agent_a1::web": false} {
		h := newHelpGate(t, "traefik_api_url: http://127.0.0.1:1\ndisabled_routes:\n  "+key+": "+snap+"\n", nil)
		h.api.Reach = &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
		w := h.do("GET", "/api/routes", "", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"rule":"Host(`+"`a`"+`)"`) != listed {
			t.Errorf("snapshot %s: %d, %s", key, w.Code, w.Body)
		}
	}
}
