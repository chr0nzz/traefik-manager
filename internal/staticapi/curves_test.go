package staticapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaticSaveChecksCurves(t *testing.T) {
	const good, bad = "serversTransport:\n  curvePreferences: [X25519MLKEM768]\n", "tcpServersTransport:\n  tls:\n    curvePreferences: [MLKEM1024]\n"
	version := "3.7.16"
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if version == "" {
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"Version": version})
	}))
	defer traefik.Close()
	r := newRig(t, "traefik_api_url: "+traefik.URL+"\n")
	save := func(content string) (int, map[string]any) {
		return r.post("/api/static/config", map[string]any{"content": content})
	}
	if code, body := save(bad); code != 400 || body["code"] != "curve_no_field" || r.read("traefik.yml") != "log: {}\n" || r.backups() != 0 {
		t.Errorf("%d %v\n%s", code, body, r.read("traefik.yml"))
	}
	if code, body := save(good); code != 400 || body["code"] != "curve_no_field" || r.read("traefik.yml") != "log: {}\n" {
		t.Errorf("a field this version does not know: %d %v", code, body)
	}
	version = "3.7.22"
	if code, body := save(strings.Replace(good, "X25519MLKEM768", "nonsense", 1)); code != 400 || body["code"] != "curve_not_accepted" {
		t.Errorf("a name nobody knows: %d %v", code, body)
	}
	if code, body := save(good); code != 200 || body["warnings"] != nil {
		t.Errorf("an accepted name: %d %v", code, body)
	}
	r.write("traefik.yml", bad)
	if code, body := save("log: {level: INFO}\n" + bad); code != 200 {
		t.Errorf("an unrelated edit: %d %v", code, body)
	}
	version = ""
	if code, body := save(good); code != 200 || !strings.Contains(fmt.Sprint(body["warnings"]), "whether it accepts X25519MLKEM768") {
		t.Errorf("an unknown version: %d %v", code, body)
	}
}
