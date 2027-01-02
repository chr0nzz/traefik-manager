package routesapi

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestATraefikThatNeverAnswersHoldsNoEdit(t *testing.T) {
	stuck := newStuck(t)
	h := newEntityGate(t, curveBase, "http: {}\n", "")
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(raw), "http://127.0.0.1:1", stuck.srv.URL, 1)), 0o600)
	f := newFileAgent(t, false, "dynamic.yml", curveBase)
	f.stuck = stuck
	ag := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
	for name, r := range map[string]*curveRig{"host": {entityGate: h}, "agent": {entityGate: ag, server: "a1"}} {
		t.Run(name, func(t *testing.T) {
			done, at := make(chan *httptest.ResponseRecorder, 1), time.Now()
			go func() {
				done <- r.profile("name", "pq", "originalName", "", "configFile", "dynamic.yml", "curvePreferences", []any{"MLKEM1024"})
			}()
			stuck.asked(t)
			if w := r.profile("name", "other", "originalName", "", "configFile", "dynamic.yml", "sniStrict", true); w.Code != 200 || time.Since(at) > 1500*time.Millisecond {
				t.Errorf("another edit waited %s: %d %s", time.Since(at), w.Code, w.Body)
			}
			w := <-done
			if w.Code != 200 || !strings.Contains(w.Body.String(), "whether it accepts MLKEM1024") || time.Since(at) > 4*time.Second {
				t.Errorf("after %s: %d %s", time.Since(at), w.Code, w.Body)
			}
			at = time.Now()
			if w := r.do("GET", "/api/traefik/curves?server="+r.server, "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"known":false`) || time.Since(at) > 3*time.Second {
				t.Errorf("the page after %s: %d %s", time.Since(at), w.Code, w.Body)
			}
		})
	}
}
