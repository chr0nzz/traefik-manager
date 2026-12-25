package launcher

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func (a *wholeApp) signedIn() appCaller {
	for _, c := range a.callers() {
		if c.name == "session" {
			return c
		}
	}
	a.t.Fatal("no such caller")
	return appCaller{}
}

func (a *wholeApp) ask(method, target, ctype, body string) *httptest.ResponseRecorder {
	return a.send(a.signedIn(), method, target, ctype, strings.NewReader(body), int64(len(body)))
}

func (a *wholeApp) reopen() {
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	g, err := gate.New(gate.Config{AppDir: root, SecretKey: []byte(strings.Repeat("k", 64)), Getenv: os.Getenv, Handlers: a.parts.handlers, Rates: a.parts.rates})
	if err != nil {
		a.t.Fatal(err)
	}
	a.gate = g
}

func (a *wholeApp) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(a.dir, name))
	return string(b)
}

func TestHalfACharacterInAConfigFileStopsNoPage(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", map[string]string{"dynamic.yml": "http:\n  routers:\n    web: {rule: \"Host(`w.test`) \\ud83d\", service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://10.0.0.1'}]}}\n  middlewares:\n    \"m\\ud83d\": {headers: {customRequestHeaders: {X: \"\\ud83d\"}}}\n"})
	for _, path := range []string{"/", "/api/routes", "/api/routes/all"} {
		if w := a.ask("GET", path, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "w.test") && path != "/" {
			t.Errorf("%s: %d %.200s", path, w.Code, w.Body)
		}
	}
}

func TestAHostThatIsNoAddressStopsNoPage(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	for _, host := range []string{"tm.test:65536", "tm.test:x", "[::1", "a b", "", "tm.test:-1", strings.Repeat("a", 5000)} {
		for _, path := range []string{"//login", "//a//b", "/login", "/"} {
			r := httptest.NewRequest("GET", "http://localhost/", nil)
			r.URL, r.RequestURI, r.Host = &url.URL{Path: path}, path, host
			r.RemoteAddr = "192.0.2.10:4242"
			w := httptest.NewRecorder()
			if a.gate.ServeHTTP(w, r); w.Code >= 500 || strings.HasPrefix(w.Header().Get("Location"), "//") {
				t.Errorf("Host %.20q, %s: %d to %q", host, path, w.Code, w.Header().Get("Location"))
			}
		}
	}
}

func TestABasePathOutsideASCIIWorks(t *testing.T) {
	b := newWholeApp(t, "http://127.0.0.1:1", nil)
	setenv(t, "BASE_PATH", "/büro")
	b.reopen()
	for _, path := range []string{"/b%C3%BCro/", "/b%C3%BCro/login"} {
		w := b.send(appCaller{}, "GET", path, "", http.NoBody, 0)
		if to := w.Header().Get("Location"); w.Code != 200 && (w.Code != 302 || !strings.HasPrefix(to, "/b%C3%BCro/")) {
			t.Errorf("%s: %d to %q", path, w.Code, to)
		}
	}
	if w := b.send(b.signedIn(), "GET", "/b%C3%BCro/", "", http.NoBody, 0); w.Code != 200 || strings.Contains(w.Body.String(), `src="/static/`) {
		t.Errorf("the page: %d", w.Code)
	}
}

func TestTabsAsAListTurnNothingOff(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", map[string]string{"manager.yml": "setup_complete: true\nauth_enabled: true\npassword_hash: x\nsession_epoch: 3\nvisible_tabs: {certs: true, plugins: true, logs: false}\n"})
	for _, body := range []string{`["certs"]`, `{"tabs": ["certs"]}`, `{"tabs": []}`, `[]`, `{"visible_tabs": ["certs"]}`, `"certs"`} {
		w := a.ask("POST", "/api/settings/tabs", jsonType, body)
		var on []string
		for _, tab := range []string{"certs", "plugins"} {
			if strings.Contains(a.read("manager.yml"), tab+": true") || strings.Contains(a.read("manager.yml"), `"`+tab+`": true`) {
				on = append(on, tab)
			}
		}
		if len(on) != 2 {
			t.Errorf("%s: %d %s, still on: %v", body, w.Code, w.Body, on)
		}
	}
}

func TestBackendsThatCannotBeReadAreNotDropped(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	for _, field := range []string{"backendsJsonHttp", "backendsJsonTcp", "backendsJsonUdp"} {
		for _, broken := range []string{`[{"address": `, `{"servers": 5}`, `{"servers": ["a:1"]}`, `[1]`, `"a:1"`} {
			form := url.Values{"serviceName": {"fresh"}, "subdomain": {"fresh.test"}, "protocol": {strings.ToLower(strings.TrimPrefix(field, "backendsJson"))}, "tcpRule": {"HostSNI(`*`)"},
				"udpEntryPoint": {"dns"}, "targetIp": {"10.0.0.9"}, "targetPort": {"80"}, field: {broken}, "csrf_token": {strings.Repeat("c", 64)}}
			w := a.ask("POST", "/save", formType, form.Encode())
			if w.Code != 400 || a.read("dynamic.yml") != a.files["dynamic.yml"] {
				t.Errorf("%s %s: %d %s", field, broken, w.Code, w.Body)
			}
			a.restore()
		}
		form := url.Values{"serviceName": {"fresh"}, "subdomain": {"fresh.test"}, "protocol": {strings.ToLower(strings.TrimPrefix(field, "backendsJson"))}, "tcpRule": {"HostSNI(`*`)"},
			"udpEntryPoint": {"dns"}, field: {`{"servers": [1, {"host": "10.0.0.9", "port": "80"}]}`}, "csrf_token": {strings.Repeat("c", 64)}}
		if w := a.ask("POST", "/save", formType, form.Encode()); w.Code != 200 || !strings.Contains(a.read("dynamic.yml"), "10.0.0.9:80") {
			t.Errorf("%s with one usable backend: %d %s", field, w.Code, w.Body)
		}
		a.restore()
	}
}
