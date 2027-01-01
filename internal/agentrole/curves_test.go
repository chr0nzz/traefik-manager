package agentrole

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheAgentChecksCurvesItself(t *testing.T) {
	version := "3.7.16"
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/version" {
			w.Write([]byte("[]"))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Version": version})
	}))
	defer traefik.Close()
	dir := t.TempDir()
	static := "log: {}\n"
	lay(t, dir, map[string]string{"config/routes.yml": sharedService, "traefik.yml": static})
	a := within(t, dir, "TRAEFIK_API_URL="+traefik.URL, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	saveStatic := func(curve string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]string{"content": "serversTransport: {curvePreferences: [" + curve + "]}\n"})
		return a.ask("POST", "/api/static", string(raw), mainKey)
	}
	saveRoute := func(curve string) *httptest.ResponseRecorder {
		return a.saveRaw("routes.yml::own", "http:\n  routers:\n    own:\n      rule: Host(`own.example.test`)\n      service: own\n  services:\n    own:\n      loadBalancer:\n        serversTransport: own-t\n"+
			"        servers:\n          - url: https://10.0.0.2\n  serversTransports:\n    own-t: {curvePreferences: ["+curve+"]}\n")
	}
	expect(t, saveStatic("X25519MLKEM768"), 400, "curve_no_field")
	expect(t, saveRoute("CurveP256"), 400, "curve_no_field")
	version = "3.7.22"
	expect(t, saveStatic("nonsense"), 400, "curve_not_accepted")
	expect(t, saveRoute("nonsense"), 400, "curve_not_accepted")
	if text(t, dir, "traefik.yml") != static || text(t, dir, "config/routes.yml") != sharedService {
		t.Error("a refused save wrote something")
	}
	expect(t, saveRoute("SecP256r1MLKEM768"), 200, "")
	version = "dev"
	for _, w := range []*httptest.ResponseRecorder{saveStatic("MLKEM1024"), saveRoute("MLKEM1024")} {
		if w.Code != 200 || !strings.Contains(w.Body.String(), "whether it accepts MLKEM1024") {
			t.Errorf("an unknown version only warns: %d %s", w.Code, w.Body)
		}
	}
}
