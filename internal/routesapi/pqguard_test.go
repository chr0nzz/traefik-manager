package routesapi

import (
	"net/http/httptest"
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

const guardNote = `managed_middlewares: {"pq::default": {kind: post-quantum-only, keep: [tm], hosts: [tm.test]}, "agent_a1::pq::default": {kind: post-quantum-only, keep: [tm], hosts: [tm.test]}}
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
		"another host":            {raw("b.test", "{}"), "", 200},
		"no profile":              {raw("tm.test", "{}"), "options: tm-compatible", 200},
		"with a resolver":         {raw("tm.test", "{certResolver: le}"), "options: tm-compatible", 200},
		"the profile itself":      {raw("tm.test", "{options: tm-compatible}"), "options: tm-compatible", 200},
		"another profile":         {raw("tm.test", "{options: mtls}"), "", 409},
		"a pattern":               {strings.Replace(raw("tm.test", "{}"), "Host(`tm.test`)", "HostRegexp(`^tm`)", 1), "", 409},
		"a pattern for others":    {strings.Replace(raw("tm.test", "{}"), "Host(`tm.test`)", "HostRegexp(`^nope$`)", 1), "", 200},
		"a pattern or everything": {strings.Replace(raw("tm.test", "{}"), "Host(`tm.test`)", "HostRegexp(`^nope$`) || PathPrefix(`/`)", 1), "", 409},
		"a second host":           {strings.Replace(raw("tm.test", "{}"), "Host(`tm.test`)", "Host(`tm.test`) || Host(`b.test`)", 1), "options: tm-compatible", 200},
		"another point":           {strings.Replace(raw("tm.test", "{}"), "websecure", "other", 1), "", 200},
	} {
		h, tr := newEntityGate(t, guardFile, "http: {}\n", guardNote), newPQTraefik(t)
		tr.routers = map[string][]any{}
		withTraefik(h, tr)
		before := h.files()[0]
		w := h.call("POST", "/api/routes/app/raw", map[string]any{"content": tc.content})
		after := h.files()[0]
		app := after[strings.Index(after, "app:"):]
		app = app[:strings.Index(app, "services:")]
		if w.Code != tc.code || tc.code != 200 && (after != before || !strings.Contains(w.Body.String(), `"code":"way_closed"`)) || strings.Contains(app, "options: tm-compatible") != (tc.want != "") {
			t.Errorf("%s: %d %s\n%s", name, w.Code, w.Body, app)
		}
		told := strings.Contains(w.Body.String(), "way to Traefik Manager")
		if want := name == "no profile" || name == "with a resolver" || name == "a second host" || tc.code != 200; told != want {
			t.Errorf("%s says %s", name, w.Body)
		}
	}
}

func TestEveryWayToSaveIsGuarded(t *testing.T) {
	h := newEntityGate(t, guardFile, "http: {}\n", guardNote+"disabled_routes: {\"old\": {\"protocol\": \"http\", \"router\": {\"rule\": \"Host(`tm.test`) && Path(`/x`)\", \"service\": \"s\", \"tls\": {}}, \"service\": {}, \"configFile\": \"\"}, \"bad\": {\"protocol\": \"http\", \"router\": {\"rule\": \"Host(`tm.test`)\", \"service\": \"s\", \"tls\": {\"options\": \"mtls\"}}, \"service\": {}}}\n")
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
		"change": {"name": "tm-compatible", "originalName": "tm-compatible", "minVersion": "VersionTLS13"},
	} {
		if w := h.saveTLS(body); w.Code != 409 || h.files() != before {
			t.Errorf("%s of the profile: %d %s", what, w.Code, w.Body)
		}
	}
	if w := h.saveTLS(map[string]any{"name": "mtls", "originalName": "mtls", "minVersion": "VersionTLS13"}); w.Code != 200 {
		t.Errorf("a change of another profile: %d %s", w.Code, w.Body)
	}
}

func TestWithoutARecordNothingIsGuarded(t *testing.T) {
	h := newEntityGate(t, guardFile, "http: {}\n", "")
	if w := h.do("POST", "/save", guardForm("tm.test", "mtls").Encode(), formHeaders); w.Code != 200 || strings.Contains(w.Body.String(), "way to Traefik Manager") {
		t.Errorf("a profile of the user with the same name: %d %s", w.Code, w.Body)
	}
}

func withTraefik(h *entityGate, tr *pqTraefik) {
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(raw), "http://127.0.0.1:1", tr.srv.URL, 1)), 0o600)
}

func TestASecondHostClosesTheWayToo(t *testing.T) {
	two := strings.Replace(guardFile, "  services:\n", "    y: {rule: \"Host(`y.test`)\", entryPoints: [websecure], service: s, tls: {}}\n  services:\n", 1)
	h := newEntityGate(t, two, "http: {}\n", guardNote)
	before := h.files()
	form := guardForm("tm.test", "")
	form.Set("subdomain", "")
	form["domains"] = []string{"tm.test", "y.test"}
	if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code != 409 || h.files() != before {
		t.Errorf("a route on the host of Traefik Manager and y, y stays on default: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	edit := guardForm("y.test", "")
	for k, v := range map[string]string{"isEdit": "true", "originalId": "tm", "routerName": "tm", "serviceName": "tm", "serviceRef": "s", "subdomain": "y"} {
		edit.Set(k, v)
	}
	edit.Del("tlsOptionsProfile")
	if w := h.do("POST", "/save", edit.Encode(), formHeaders); w.Code != 409 || h.files() != before {
		t.Errorf("the route moved to a host on default: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func editTM(h *entityGate, subdomain, options string) *httptest.ResponseRecorder {
	form := guardForm(subdomain+".test", options)
	for k, v := range map[string]string{"isEdit": "true", "originalId": "tm", "routerName": "tm", "serviceName": "tm", "serviceRef": "s"} {
		form.Set(k, v)
	}
	return h.do("POST", "/save", form.Encode(), formHeaders)
}

func TestTheGuardFollowsTheRouteToItsNewAddress(t *testing.T) {
	h := newEntityGate(t, guardFile, "http: {}\n", guardNote)
	if w := editTM(h, "tm2", "tm-compatible"); w.Code != 200 || !strings.Contains(h.files()[0], "tm2.test") {
		t.Fatalf("%d %s\n%s", w.Code, w.Body, h.files()[0])
	}
	before := h.files()
	if w := h.do("POST", "/save", guardForm("tm2.test", "mtls").Encode(), formHeaders); w.Code != 409 || h.files() != before {
		t.Errorf("another profile at the new address: %d %s", w.Code, w.Body)
	}
	if w := h.do("POST", "/save", guardForm("tm2.test", "").Encode(), formHeaders); w.Code != 200 || strings.Count(h.files()[0], "options: tm-compatible") != 2 || !strings.Contains(w.Body.String(), "got the TLS profile") {
		t.Errorf("no profile at the new address: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestARefusalNamesTheWayOut(t *testing.T) {
	two := strings.Replace(guardFile, "  services:\n", "    y: {rule: \"Host(`y.test`)\", entryPoints: [websecure], service: s, tls: {}}\n  services:\n", 1)
	const other = "On y.test, y@file uses another TLS profile. Give it the profile tm-compatible first, or leave out that host"
	h := newEntityGate(t, two, "http: {}\n", guardNote)
	form := func(options string) string {
		f := guardForm("tm.test", options)
		f.Set("subdomain", "")
		f["domains"] = []string{"tm.test", "y.test"}
		return f.Encode()
	}
	for name, tc := range map[string]struct {
		w    *httptest.ResponseRecorder
		want string
	}{
		"no profile, a second host":    {h.do("POST", "/save", form(""), formHeaders), other},
		"its profile, a second host":   {h.do("POST", "/save", form("tm-compatible"), formHeaders), other},
		"moved to a host with another": {editTM(h, "y", "tm-compatible"), other},
		"another profile on the host":  {h.do("POST", "/save", guardForm("tm.test", "mtls").Encode(), formHeaders), "Choose no profile or tm-compatible"},
		"another profile, two hosts":   {h.do("POST", "/save", form("mtls"), formHeaders), "Choose no profile or tm-compatible"},
		"a change of the profile":      {h.saveTLS(map[string]any{"name": "tm-compatible", "originalName": "tm-compatible", "minVersion": "VersionTLS13"}), "first use Allow all devices again, then Remove the profile again"},
	} {
		if tc.w.Code != 409 || !strings.Contains(tc.w.Body.String(), tc.want) {
			t.Errorf("%s: %d %s", name, tc.w.Code, tc.w.Body)
		}
	}
	form2 := map[string]any{"content": "http:\n  routers:\n    y:\n      rule: Host(`y.test`)\n      entryPoints: [websecure]\n      service: s\n      tls: {options: tm-compatible}\n"}
	if w := h.call("POST", "/api/routes/y/raw", form2); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := h.do("POST", "/save", form(""), formHeaders); w.Code != 200 {
		t.Errorf("the advice does not help: %d %s", w.Code, w.Body)
	}
}

func TestASaveSaysWhenTraefikWasSilent(t *testing.T) {
	const said = "Traefik did not say which routes it serves"
	for _, silent := range []bool{true, false} {
		for _, file := range []string{guardFile, "http: {routers: {app: {rule: \"Host(`app.test`)\", service: s, tls: {}}}, services: {s: {loadBalancer: {servers: [{url: \"http://10.0.0.1\"}]}}}}\n"} {
			h, tr := newEntityGate(t, file, "http: {}\n", guardNote), newPQTraefik(t)
			if !silent {
				withTraefik(h, tr)
			}
			for what, w := range map[string]*httptest.ResponseRecorder{
				"form":       h.do("POST", "/save", guardForm("b.test", "").Encode(), formHeaders),
				"raw":        h.call("POST", "/api/routes/app/raw", map[string]any{"content": "http:\n  routers:\n    app:\n      rule: Host(`c.test`)\n      service: s\n      tls: {}\n"}),
				"self route": h.call("POST", "/api/settings/self-route", map[string]any{"domain": "own.test", "service_url": "http://10.0.0.1"}),
			} {
				if w.Code != 200 || strings.Contains(w.Body.String(), said) != silent {
					t.Errorf("%s, silent %v: %d %s", what, silent, w.Code, w.Body)
				}
			}
		}
	}
}

func TestEveryEntryPointIsGuardedOnItsOwn(t *testing.T) {
	h := newEntityGate(t, strings.Replace(guardFile, "  services:\n", "    inside: {rule: \"Host(`tm.test`)\", entryPoints: [internal], service: s, tls: {}}\n  services:\n", 1), "http: {}\n", guardNote)
	before := h.files()
	if w := h.do("POST", "/save", guardForm("tm.test", "mtls").Encode(), formHeaders); w.Code != 409 || h.files() != before {
		t.Errorf("the open entry point was closed, the other one never was open: %d %s", w.Code, w.Body)
	}
	form := guardForm("tm.test", "mtls")
	form.Set("entryPoints", "internal")
	if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code != 200 {
		t.Errorf("an entry point that was not open: %d %s", w.Code, w.Body)
	}
}

func TestARouteKeepsTheProfileNobodyMentioned(t *testing.T) {
	for name, change := range map[string]func(f url.Values){
		"another host":        func(f url.Values) { f.Set("subdomain", "new") },
		"another entry point": func(f url.Values) { f.Set("entryPoints", "other") },
		"another name":        func(f url.Values) { f.Set("routerName", "tm2"); f.Set("serviceName", "tm2") },
	} {
		for _, note := range []string{"", guardNote} {
			h := newEntityGate(t, guardFile, "http: {}\n", note)
			form := guardForm("tm.test", "")
			for k, v := range map[string]string{"isEdit": "true", "originalId": "tm", "routerName": "tm", "serviceName": "tm"} {
				form.Set(k, v)
			}
			form.Del("tlsOptionsProfile")
			change(form)
			if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code != 200 || strings.Count(h.files()[0], "options: tm-compatible") != 1 {
				t.Errorf("%s: %d %s\n%s", name, w.Code, w.Body, h.files()[0])
			}
		}
	}
	h := newEntityGate(t, guardFile, "http: {}\n", "")
	form := guardForm("tm.test", "mtls")
	for k, v := range map[string]string{"isEdit": "true", "originalId": "tm", "routerName": "tm", "serviceName": "tm"} {
		form.Set(k, v)
	}
	if w := h.do("POST", "/save", form.Encode(), formHeaders); w.Code != 200 || strings.Contains(h.files()[0], "options: tm-compatible") {
		t.Errorf("another value was sent: %d %s\n%s", w.Code, w.Body, h.files()[0])
	}
}

func TestARouteFromDockerIsGuarded(t *testing.T) {
	bare := strings.Replace(guardFile, "    tm: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}\n", "", 1)
	h, tr := newEntityGate(t, bare, "http: {}\n", strings.ReplaceAll(guardNote, "keep: [tm], ", "strict: true, ")), newPQTraefik(t)
	tr.routers["http"] = []any{liveRouter("tm@docker", "Host(`tm.test`)", "tm-compatible@file")}
	withTraefik(h, tr)
	before := h.files()
	if w := h.do("DELETE", "/api/tls-options/tm-compatible?configFile=dynamic.yml", "", nil); w.Code != 409 || h.files() != before {
		t.Errorf("the profile was deleted: %d %s", w.Code, w.Body)
	}
	if w := h.do("POST", "/save", guardForm("tm.test", "mtls").Encode(), formHeaders); w.Code != 409 || h.files() != before {
		t.Errorf("another profile: %d %s", w.Code, w.Body)
	}
	if w := h.do("POST", "/save", guardForm("tm.test", "").Encode(), formHeaders); w.Code != 200 || strings.Count(h.files()[0], "options: tm-compatible") != 1 {
		t.Errorf("no profile: %d %s\n%s", w.Code, w.Body, h.files()[0])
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
	h := newEntityGate(t, guardFile, "http: {}\n", guardNote)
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
