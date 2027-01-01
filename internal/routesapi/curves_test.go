package routesapi

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

type curveRig struct {
	*entityGate
	server string
	text   func() string
}

func (r *curveRig) saved(form map[string]string) *httptest.ResponseRecorder {
	r.t.Helper()
	v := url.Values{}
	for k, x := range form {
		v[k] = strings.Split(x, "|")
	}
	if r.server != "" {
		v.Set("agent_id", r.server)
	}
	return r.do("POST", "/save", v.Encode(), formHeaders)
}

func (r *curveRig) profile(more ...any) *httptest.ResponseRecorder {
	r.t.Helper()
	return r.saveTLS(with(map[string]any{"server": r.server}, more...))
}

func onTraefik(t *testing.T, version, config string, run func(r *curveRig)) {
	t.Run("host on "+version, func(t *testing.T) {
		traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/version" || version == "" {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"Version": version})
		}))
		defer traefik.Close()
		h := newEntityGate(t, config, "http: {}\n", "")
		raw, _ := os.ReadFile(h.settings)
		os.WriteFile(h.settings, []byte(strings.Replace(string(raw), "http://127.0.0.1:1", traefik.URL, 1)), 0o600)
		run(&curveRig{h, "", func() string { return h.files()[0] }})
	})
	t.Run("agent on "+version, func(t *testing.T) {
		f := newFileAgent(t, false, "dynamic.yml", config)
		f.version = version
		h := &entityGate{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
		run(&curveRig{h, "a1", func() string { return f.files["dynamic.yml"] }})
	})
}

const curveBase = "http:\n  routers:\n    web: {rule: Host(`w`), service: web-service}\n  services:\n    web-service: {loadBalancer: {servers: [{url: 'http://10.0.0.1:80'}]}}\n"

func curveRoute(more ...string) map[string]string {
	form := map[string]string{"serviceName": "fresh", "subdomain": "fresh.example.com", "protocol": "http", "targetIp": "10.0.0.9", "targetPort": "80", "configFile": "dynamic.yml"}
	for i := 0; i < len(more); i += 2 {
		form[more[i]] = more[i+1]
	}
	return form
}

func TestSavesRefuseCurvesTraefikDoesNotAccept(t *testing.T) {
	tcp := map[string]string{"serviceName": "db", "protocol": "tcp", "routerRule": "HostSNI(`*`)", "targetIp": "|10.0.0.9", "targetPort": "|5432", "configFile": "dynamic.yml", "tcpBackendTls": "true", "entryPoints": "db"}
	saves := map[string]func(r *curveRig, curve string) *httptest.ResponseRecorder{
		"TLS profile": func(r *curveRig, curve string) *httptest.ResponseRecorder {
			return r.profile("name", "pq", "originalName", "", "configFile", "dynamic.yml", "curvePreferences", []any{curve})
		},
		"HTTP transport": func(r *curveRig, curve string) *httptest.ResponseRecorder {
			return r.saved(curveRoute("targetScheme", "https", "stCurvePreferences", curve))
		},
		"TCP transport": func(r *curveRig, curve string) *httptest.ResponseRecorder {
			form := maps.Clone(tcp)
			form["tcpStCurvePreferences"] = curve
			return r.saved(form)
		},
	}
	for name, save := range saves {
		t.Run(name, func(t *testing.T) {
			if name != "TLS profile" {
				for version, curve := range map[string]string{"3.7.16": "X25519MLKEM768", "3.4.5": "X25519"} {
					onTraefik(t, version, curveBase, func(r *curveRig) {
						if w := save(r, curve); w.Code != 400 || !strings.Contains(w.Body.String(), "curve_no_field") || r.text() != curveBase {
							r.t.Errorf("a field Traefik does not know: %d %s", w.Code, w.Body)
						}
					})
				}
				onTraefik(t, "3.7.22", curveBase, func(r *curveRig) {
					if w := save(r, "MLKEM1024"); w.Code != 200 || strings.Contains(w.Body.String(), "warnings") || !strings.Contains(r.text(), "MLKEM1024") {
						r.t.Errorf("an accepted name: %d %s\n%s", w.Code, w.Body, r.text())
					}
				})
				return
			}
			onTraefik(t, "3.7.16", curveBase, func(r *curveRig) {
				w := save(r, "MLKEM1024")
				if w.Code != 400 || !strings.Contains(w.Body.String(), "curve_not_accepted") || !strings.Contains(w.Body.String(), "Traefik 3.7.16 does not accept MLKEM1024") {
					r.t.Errorf("%d %s", w.Code, w.Body)
				}
				if r.text() != curveBase {
					r.t.Errorf("something was written\n%s", r.text())
				}
				w = save(r, "SecP256r1MLKEM768")
				if w.Code != 200 || strings.Contains(w.Body.String(), "warnings") || !strings.Contains(r.text(), "SecP256r1MLKEM768") {
					r.t.Errorf("an accepted name: %d %s\n%s", w.Code, w.Body, r.text())
				}
			})
			onTraefik(t, "3.4.5", curveBase, func(r *curveRig) {
				if w := save(r, "X25519MLKEM768"); w.Code != 400 || !strings.Contains(w.Body.String(), "accepts no post-quantum names") || r.text() != curveBase {
					r.t.Errorf("%d %s", w.Code, w.Body)
				}
				if w := save(r, "X25519"); w.Code != 200 {
					r.t.Errorf("a classic name: %d %s", w.Code, w.Body)
				}
			})
			onTraefik(t, "", curveBase, func(r *curveRig) {
				w := save(r, "MLKEM1024")
				var body struct{ Warnings []string }
				json.Unmarshal(w.Body.Bytes(), &body)
				if w.Code != 200 || len(body.Warnings) != 1 || !strings.Contains(body.Warnings[0], "whether it accepts MLKEM1024") || !strings.Contains(r.text(), "MLKEM1024") {
					r.t.Errorf("an unknown version only warns: %d %s", w.Code, w.Body)
				}
			})
		})
	}
}

const curveBroken = `http:
  routers:
    web: {rule: Host(` + "`w`" + `), service: web-service, tls: {options: pq}}
  services:
    web-service: {loadBalancer: {serversTransport: web-transport, servers: [{url: 'https://10.0.0.1:443'}]}}
  serversTransports:
    web-transport: {curvePreferences: [MLKEM1024]}
tls:
  options:
    pq: {minVersion: VersionTLS13, curvePreferences: [SecP256r1MLKEM768, X25519MLKEM768]}
`

func TestAFileWithSuchANameCanStillBeEdited(t *testing.T) {
	onTraefik(t, "3.5.6", curveBroken, func(r *curveRig) {
		form := r.shownProfile("pq", r.server)
		for what, body := range map[string]map[string]any{
			"another field": with(form, "sniStrict", true),
			"rename":        with(form, "name", "modern"),
		} {
			if w := r.saveTLS(body); w.Code != 200 {
				r.t.Errorf("%s: %d %s", what, w.Code, w.Body)
			}
			if name := body["name"]; name != "pq" {
				if w := r.saveTLS(with(form, "name", "pq", "originalName", name)); w.Code != 200 {
					r.t.Errorf("back: %d %s", w.Code, w.Body)
				}
			}
		}
		if w := r.saveTLS(with(form, "curvePreferences", []any{"SecP256r1MLKEM768", "SecP384r1MLKEM1024"})); w.Code != 400 || !strings.Contains(w.Body.String(), "SecP384r1MLKEM1024 as") {
			r.t.Errorf("another wrong name: %d %s", w.Code, w.Body)
		}
		for _, enable := range []bool{false, true} {
			w := r.call("POST", "/api/routes/web/toggle", map[string]any{"enable": enable, "agent_id": r.server})
			if w.Code != 200 {
				r.t.Errorf("switching the route %v: %d %s", enable, w.Code, w.Body)
			}
		}
		if !strings.Contains(r.text(), "MLKEM1024") {
			r.t.Errorf("the transport is gone\n%s", r.text())
		}
		if w := r.saveTLS(with(form, "curvePreferences", []any{"X25519MLKEM768"})); w.Code != 200 || strings.Contains(r.text(), "SecP256r1MLKEM768") {
			r.t.Errorf("the repair: %d %s\n%s", w.Code, w.Body, r.text())
		}
	})
}

func TestRawRouteSaveChecksCurves(t *testing.T) {
	onTraefik(t, "3.5.6", curveBroken, func(r *curveRig) {
		if r.server != "" {
			return
		}
		w := r.do("GET", "/api/routes/web/raw", "", nil)
		var shown struct{ Raw string }
		json.Unmarshal(w.Body.Bytes(), &shown)
		if !strings.Contains(shown.Raw, "MLKEM1024") {
			r.t.Fatalf("%d %s", w.Code, w.Body)
		}
		save := func(content string) *httptest.ResponseRecorder {
			return r.call("POST", "/api/routes/web/raw", map[string]any{"content": content, "applyShared": true})
		}
		if w := save(strings.Replace(shown.Raw, "[MLKEM1024]", "[MLKEM1024, nonsense]", 1)); w.Code != 400 || !strings.Contains(w.Body.String(), "does not accept nonsense") || r.text() != curveBroken {
			r.t.Errorf("%d %s", w.Code, w.Body)
		}
		if w := save(strings.Replace(shown.Raw, "10.0.0.1", "10.0.0.2", 1)); w.Code != 200 {
			r.t.Errorf("an unrelated edit: %d %s", w.Code, w.Body)
		}
	})
	onTraefik(t, "", curveBase, func(r *curveRig) {
		if r.server != "" {
			return
		}
		content := "http:\n  routers:\n    web: {rule: Host(`w`), service: web-service}\n  services:\n    web-service: {loadBalancer: {serversTransport: web-transport, servers: [{url: 'https://10.0.0.1'}]}}\n" +
			"  serversTransports:\n    web-transport: {curvePreferences: [MLKEM1024]}\n"
		w := r.call("POST", "/api/routes/web/raw", map[string]any{"content": content, "applyShared": true})
		if w.Code != 200 || !strings.Contains(w.Body.String(), "whether it accepts MLKEM1024") {
			r.t.Errorf("%d %s", w.Code, w.Body)
		}
	})
}

func TestThePageGetsTheTable(t *testing.T) {
	ask := func(r *curveRig) (int, map[string]any) {
		w := r.do("GET", "/api/traefik/curves?server="+r.server, "", nil)
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
	onTraefik(t, "3.7.21", curveBase, func(r *curveRig) {
		code, body := ask(r)
		strict, _ := body["strict"].([]any)
		if code != 200 || body["known"] != true || body["version"] != "3.7.21" || body["default"] != true || body["warns"] != false || !slices.Equal(strict, []any{"X25519MLKEM768", "SecP256r1MLKEM768", "SecP384r1MLKEM1024", "MLKEM1024"}) ||
			len(body["accepted"].([]any)) != 4 || !slices.Contains(body["classic"].([]any), any("secp256r1")) {
			r.t.Errorf("%d %v", code, body)
		}
	})
	onTraefik(t, "", curveBase, func(r *curveRig) {
		if code, body := ask(r); code != 200 || body["known"] != false || len(body["strict"].([]any)) != 0 {
			r.t.Errorf("%d %v", code, body)
		}
	})
	h := newEntityGate(t, curveBase, "", "")
	h.refuses("unknown agent", h.do("GET", "/api/traefik/curves?server=zz", "", nil), 404, "Agent not found")
}
