package routesapi

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestAFailedAgentSaveLeavesNoRowBehind(t *testing.T) {
	for _, status := range []int{0, 500, 409} {
		f := newFileAgent(t, false, "dynamic.yml", serverFile)
		f.onPost = func(string) int { return status }
		h := agentGate(t, map[string]string{"a1": f.srv.URL})
		form := url.Values{"serviceName": {"fresh"}, "protocol": {"http"}, "subdomain": {"fresh.test"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}, "agent_id": {"a1"},
			"insecureSkipVerify": {"true"}, "headersPresetPresent": {"true"}, "headersPresetEnabled": {"true"}}
		w := h.doForm("/save", form.Encode())
		settings, _ := os.ReadFile(h.settings)
		if row := strings.Contains(string(settings), "fresh-headers"); row != (status == 0) || (w.Code == 200) != (status == 0) {
			t.Errorf("agent answers %d: %d %s, row in manager.yml %v", status, w.Code, w.Body, row)
		}
	}
}
