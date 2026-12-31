package routesapi

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

const guardFile = `http:
  routers:
    tm: {rule: "Host(` + "`tm.test`" + `)", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}
    app: {rule: "Host(` + "`app.test`" + `)", entryPoints: [websecure], service: s, tls: {}}
  services:
    s: {loadBalancer: {servers: [{url: "http://10.0.0.1"}]}}
tls:
  options:
    tm-compatible: {minVersion: VersionTLS12}
    mtls: {clientAuth: {clientAuthType: RequireAnyClientCert}}
`

const guardNote = `managed_middlewares: {"agent_a1::pq::default": {kind: post-quantum-only, keep: [tm]}}
`

func guardForm(host, options string) url.Values {
	return url.Values{"serviceName": {"new"}, "routerName": {"new"}, "protocol": {"http"}, "rule": {"Host(`" + host + "`)"}, "subdomain": {strings.Split(host, ".")[0]}, "domains": {"test"},
		"targetIp": {"10.0.0.9"}, "targetPort": {"80"}, "scheme": {"http"}, "entryPoints": {"websecure"}, "tlsOptions": {options}, "tlsOptionsProfile": {options}, "certResolver": {"le"}, "configFile": {""}}
}

func TestARouteOnTheHostOfTMGetsItsProfile(t *testing.T) {
	raw := func(host, tls string) string {
		return "http:\n  routers:\n    app:\n      rule: Host(`" + host + "`)\n      entryPoints: [websecure]\n      service: s\n      tls: " + tls + "\n"
	}
	for name, tc := range map[string]struct {
		content, want string
		code          int
	}{
		"another host":       {raw("b.test", "{}"), "", 200},
		"no profile":         {raw("tm.test", "{}"), "options: tm-compatible", 200},
		"with a resolver":    {raw("tm.test", "{certResolver: le}"), "options: tm-compatible", 200},
		"the profile itself": {raw("tm.test", "{options: tm-compatible}"), "options: tm-compatible", 200},
		"another profile":    {raw("tm.test", "{options: mtls}"), "", 409},
		"a pattern":          {strings.Replace(raw("tm.test", "{}"), "Host(`tm.test`)", "HostRegexp(`^tm`)", 1), "", 200},
		"another point":      {strings.Replace(raw("tm.test", "{}"), "websecure", "other", 1), "", 200},
	} {
		h := newEntityGate(t, guardFile, "http: {}\n", "")
		before := h.files()[0]
		w := h.call("POST", "/api/routes/app/raw", map[string]any{"content": tc.content})
		after := h.files()[0]
		app := after[strings.Index(after, "app:"):]
		app = app[:strings.Index(app, "services:")]
		if w.Code != tc.code || tc.code != 200 && (after != before || !strings.Contains(w.Body.String(), `"code":"way_closed"`)) || strings.Contains(app, "options: tm-compatible") != (tc.want != "") {
			t.Errorf("%s: %d %s\n%s", name, w.Code, w.Body, app)
		}
		told := strings.Contains(w.Body.String(), "address of Traefik Manager")
		if want := name == "no profile" || name == "with a resolver" || name == "another profile" || name == "a pattern"; told != want {
			t.Errorf("%s says %s", name, w.Body)
		}
	}
}

func TestEveryWayToSaveIsGuarded(t *testing.T) {
	h := newEntityGate(t, guardFile, "http: {}\n", "disabled_routes: {\"old\": {\"protocol\": \"http\", \"router\": {\"rule\": \"Host(`tm.test`) && Path(`/x`)\", \"service\": \"s\", \"tls\": {}}, \"service\": {}, \"configFile\": \"\"}, \"bad\": {\"protocol\": \"http\", \"router\": {\"rule\": \"Host(`tm.test`)\", \"service\": \"s\", \"tls\": {\"options\": \"mtls\"}}, \"service\": {}}}\n")
	if w := h.do("POST", "/save", guardForm("tm.test", "").Encode(), formHeaders); w.Code != 200 || strings.Count(h.files()[0], "options: tm-compatible") != 2 || !strings.Contains(w.Body.String(), "got the TLS profile") {
		t.Errorf("form: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	if w := h.call("POST", "/api/routes/old/toggle", map[string]any{"enable": true}); w.Code != 200 || strings.Count(h.files()[0], "options: tm-compatible") != 3 {
		t.Errorf("toggle: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	before := h.files()
	if w := h.call("POST", "/api/routes/bad/toggle", map[string]any{"enable": true}); w.Code != 409 || h.files() != before || !strings.Contains(h.manager(), "bad") {
		t.Errorf("toggle with another profile: %d %s", w.Code, w.Body)
	}
	for what, body := range map[string]map[string]any{
		"rename": {"name": "other", "originalName": "tm-compatible"},
		"strict": {"name": "tm-compatible", "originalName": "tm-compatible", "minVersion": "VersionTLS13", "curvePreferences": "X25519MLKEM768"},
	} {
		if w := h.saveTLS(body); w.Code != 409 || h.files() != before {
			t.Errorf("%s of the profile: %d %s", what, w.Code, w.Body)
		}
	}
	if w := h.saveTLS(map[string]any{"name": "tm-compatible", "originalName": "tm-compatible", "minVersion": "VersionTLS13"}); w.Code != 200 {
		t.Errorf("a harmless change of the profile: %d %s", w.Code, w.Body)
	}
}

func TestWithoutAKeptWayNothingIsGuarded(t *testing.T) {
	h := newEntityGate(t, strings.NewReplacer("{options: tm-compatible}", "{}", "    tm-compatible: {minVersion: VersionTLS12}\n", "").Replace(guardFile), "http: {}\n", "")
	if w := h.do("POST", "/save", guardForm("tm.test", "").Encode(), formHeaders); w.Code != 200 || strings.Contains(h.files()[0], "tm-compatible") || strings.Contains(w.Body.String(), "warnings") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAnAgentIsGuardedToo(t *testing.T) {
	h, f := pqAgentGate(t)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, append(raw, []byte(guardNote)...), 0o600)
	f.names, f.files = []string{"a.yml", "b.yml"}, map[string]string{"a.yml": guardFile, "b.yml": "http: {}\n"}
	form := guardForm("tm.test", "")
	form.Set("agent_id", "a1")
	w := h.do("POST", "/save", form.Encode(), formHeaders)
	all := ""
	for _, text := range f.files {
		all += text
	}
	if w.Code != 200 || strings.Count(all, "options: tm-compatible") != 2 || !strings.Contains(w.Body.String(), "got the TLS profile") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, all)
	}
}

func TestTheSelfRouteKeepsItsProfile(t *testing.T) {
	h := newEntityGate(t, guardFile, "http: {}\n", "")
	w := h.call("POST", "/api/settings/self-route", map[string]any{"domain": "new.test", "service_url": "http://10.0.0.1", "router_name": "tm", "entry_point": "websecure"})
	if text := h.files()[0]; w.Code != 200 || !strings.Contains(text, "new.test") || strings.Count(text, "options: tm-compatible") != 1 || !strings.Contains(text, "    tm-compatible:") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, text)
	}
	dir := h.dir + "/conf"
	os.Mkdir(dir, 0o755)
	h.env["CONFIG_DIR"], h.env["CONFIG_PATHS"] = dir, ""
	own := dir + "/traefik-manager-self.yml"
	os.WriteFile(own, []byte(strings.ReplaceAll(guardFile, " tm:", " traefik-manager:")), 0o644)
	w = h.call("POST", "/api/settings/self-route", map[string]any{"domain": "new.test", "service_url": "http://10.0.0.1"})
	raw, _ := os.ReadFile(own)
	if text := string(raw); w.Code != 200 || !strings.Contains(text, "new.test") || !strings.Contains(text, "options: tm-compatible") || !strings.Contains(text, "tm-compatible:") {
		t.Errorf("own file: %d %s\n%s", w.Code, w.Body, text)
	}
}
