package agentrole

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestARefusalOfLAPIIsNotARefusedAgentKey(t *testing.T) {
	status := 0
	api := spying(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		fmt.Fprint(w, `{"message":"cookie token is empty"}`)
	})
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL="+api.URL, "CROWDSEC_API_KEY=made-up-bouncer-key")
	for _, status = range []int{304, 400, 401, 403, 404, 407, 429, 500, 503} {
		for _, c := range lapiCalls {
			w := a.ask(c[0], c[1], c[2], mainKey)
			if strings.HasSuffix(c[1], "summary") {
				continue
			}
			want := "crowdsec_unavailable"
			switch {
			case c[0] != "GET" && (status == 401 || status == 403):
				want = "crowdsec_refused"
			case c[0] == "POST":
				want = "decision_add_failed"
			case c[0] == "DELETE":
				want = "decision_delete_failed"
			}
			if w.Code != http.StatusBadGateway || codeOf(w) != want || !strings.Contains(w.Body.String(), fmt.Sprint(status)) {
				t.Errorf("%d on %s %s: %d %s", status, c[0], c[1], w.Code, w.Body)
			}
		}
	}
	if w := a.ask("POST", "/api/crowdsec/decisions", lapiCalls[4][2], "wrong"); w.Code != 401 || codeOf(w) != "unauthorized" {
		t.Errorf("a wrong agent key: %d %s", w.Code, w.Body)
	}
}

func TestARefusalOfTraefikIsNotARefusedAgentKey(t *testing.T) {
	api := spying(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "TRAEFIK_API_URL="+api.URL)
	for _, path := range []string{"routers", "services", "middlewares", "entrypoints", "version", "overview", "router/http/a"} {
		if w := a.ask("GET", "/api/traefik/"+path, "", mainKey); w.Code != 502 || !strings.Contains(codeOf(w), "traefik_unavailable") || !strings.Contains(w.Body.String(), "401") {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if len(api.take()) == 0 {
		t.Error("Traefik was not asked")
	}
}
