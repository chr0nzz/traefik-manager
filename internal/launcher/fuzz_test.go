package launcher

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/policy"
)

func fuzzable(a *wholeApp) []*policy.Policy {
	var out []*policy.Policy
	for _, p := range policy.Default().All() {
		switch p.Endpoint {
		case "api_geoip_update", "api_static_restart", "api_cs_unban", "api_plugin_catalog", "api_manager_version", "api_git_backup_push", "api_git_backup_test", "oidc_login", "oidc_callback":
		default:
			out = append(out, p)
		}
	}
	return out
}

func FuzzRequests(f *testing.F) {
	for i, b := range oddBodies {
		if len(b.body) < 1<<16 {
			f.Add(uint16(i*7), "x", "server=a;b&agent_id=%ff", b.ctype, []byte(b.body))
		}
	}
	for i, path := range []string{"a//b", "%0a", "%ff", "../x", "a%2Fb", "{{x}}", "::", "%00", strings.Repeat("a/", 300)} {
		f.Add(uint16(i*31), path, "lang=%zz&url=http://%zz&fallback=;&servers=&lines=9e9", formType, []byte("serviceName=x&protocol=tcp&targetIp=%C3%A9&isEdit=true&originalId=web"))
	}
	f.Add(uint16(400), "web", "", jsonType, []byte(`{"content": "http: {routers: {web: {rule: x}}}", "enable": 1.5, "agent_id": "a1", "section": "api", "action": "set", "data": {}, "name": ["x"], "certs": [{"main": 5}]}`))
	a := newWholeApp(f, "http://127.0.0.1:1", nil)
	routes := fuzzable(a)
	f.Fuzz(func(t *testing.T, which uint16, part, query, ctype string, body []byte) {
		p := routes[int(which)%len(routes)]
		path := ruleVar.ReplaceAllStringFunc(p.Rule, func(m string) string {
			if strings.HasPrefix(m, "<int:") {
				return "12"
			}
			return url.PathEscape(part)
		})
		a.logs.Reset()
		for _, c := range []appCaller{a.callers()[0], a.callers()[refusedCallers], a.callers()[refusedCallers+1]} {
			a.restore()
			start := time.Now()
			w := a.send(c, p.Method, path+"?"+strings.Map(printable, query), strings.Map(printable, ctype), strings.NewReader(string(body)), int64(len(body)))
			if w == nil {
				return
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("%s %s as %s took %v", p.Method, path, c.name, took)
			}
			if w.Code == http.StatusInternalServerError || strings.Contains(w.Body.String(), appSecret) || strings.Contains(w.Body.String(), `"try_again"`) {
				t.Errorf("%s %s?%q as %s, %q: %d %.400s\n%s", p.Method, path, query, c.name, ctype, w.Code, w.Body, a.logs.String())
			}
		}
	})
}

func printable(r rune) rune {
	if r <= 0x20 || r == 0x7f || r == '#' {
		return -1
	}
	return r
}

var outsideAnswers = []string{`{"a": NaN}`, `[NaN]`, `["\ud800"]`, `[[[[[[[[[[`, strings.Repeat("[", 3000) + strings.Repeat("]", 3000), "<html>", "", "null", "5", `"x"`, "true", `{"files": 5}`,
	`{"files": [{"name": 5}]}`, `{"files": [{"name": "a.yml", "content": "http: {}"}, {"name": "a.yml", "content": "http: [1]"}]}`, `{"files": [null, "x"]}`, `{"a": 1, "a": {"b": 2}}`,
	"\xef\xbb\xbf[]", "\xff\xfe[\x00]\x00", "[\"\xff\"]", `[{"name": 5, "rule": [1], "service": {"a": 1}, "provider": 7, "tls": "x", "entryPoints": 5, "middlewares": {"a": 1}, "usedBy": 5}]`,
	`{"http": [{"name": {"a": 1}, "tls": {"certResolver": [1], "options": 5}}], "tcp": "x", "udp": {"a": 1}, "complete": false, "udp_error": 5}`,
	`{"new": [{"id": 1e30, "value": 5, "duration": "x", "until": 5}], "deleted": {"a": 1}}`, `[{"id": {"a": 1}, "decisions": 5, "source": "x", "events": [5]}]`,
	`{"content": 5, "path": [1]}`, `{"content": "a: [", "error": {"a": 1}, "code": 5, "params": "x"}`, `{"certs": [5, {"main": {"a": 1}, "sans": 5}], "available": "x"}`,
	`{"version": {"a": [1]}, "Version": 5}`, `{"commits": 5}`, `{"traefik": 1, "providers": 5}`, `[99999999999999999999999999, -0.0, 1e999]`}

var readsOutside = []string{"/", "/api/routes", "/api/routes/all", "/api/traefik/routers", "/api/traefik/services", "/api/traefik/middlewares", "/api/traefik/overview", "/api/traefik/version", "/api/traefik/entrypoints",
	"/api/traefik/router/http/web", "/api/static/status", "/api/static/config?server=a1", "/api/certs", "/api/certs/usage", "/api/certs/usage?server=a1", "/api/certs/manage?server=a1", "/api/tls-options?server=a1",
	"/api/manager/router-names?server=a1", "/api/traefik/services?agent_id=a1", "/api/agents/a1/routes", "/api/agents/a1/health", "/api/agents/a1/cert-resolvers", "/api/agents/proxy/a1/configs", "/api/agents/proxy/a1/static",
	"/api/crowdsec/decisions?full=1", "/api/crowdsec/decisions/search", "/api/crowdsec/alerts?full=1", "/api/crowdsec/summary?full=1", "/api/settings/self-route?hostname=w.test", "/api/ping?url=http://w.test"}

var writesOutside = [][3]string{{"/save", formType, "serviceName=x&protocol=http&targetIp=h&targetPort=1&httpRule=Host(`x`)&agent_id=a1"}, {"/delete/web", formType, "agent_id=a1"},
	{"/save-middleware", formType, "middlewareName=m&middlewareContent=compress:+{}&agent_id=a1"}, {"/delete-middleware/gzip", formType, "agent_id=a1"}, {"/api/routes/web/toggle", jsonType, `{"enable": false, "agent_id": "a1"}`},
	{"/api/certs/delete", jsonType, `{"server": "a1", "certs": [{"resolver": "le", "main": "a"}]}`}, {"/api/agents/proxy/a1/static", jsonType, `{"content": "a: 1"}`}, {"/api/settings/test-connection", jsonType, `{"url": "OUTSIDE"}`},
	{"/api/plugins/install", jsonType, `{"server": "a1", "static_yaml": "experimental: {plugins: {p: {moduleName: github.com/a/p, version: v1}}}"}`}, {"/api/crowdsec/decisions", jsonType, `{"value": "10.1.1.1"}`},
	{"/api/tls-options", jsonType, `{"server": "a1", "name": "x", "minVersion": "VersionTLS12"}`}, {"/api/services", jsonType, `{"agent_id": "a1", "name": "x", "type": "loadBalancer", "servers": ["http://h"]}`}}

func FuzzOutsideAnswers(f *testing.F) {
	for i, text := range outsideAnswers {
		f.Add([]byte(text), uint8(i), []string{"application/json", "text/plain", "application/json; charset=utf-16", "text/html; charset=latin1", ""}[i%5], "2")
	}
	for _, status := range []uint8{1, 2, 3, 4, 5, 6} {
		f.Add([]byte(`{"error": {"a": 1}, "code": "x"}`), status*32, "application/json", "\u00b2")
	}
	var said atomic.Pointer[func(w http.ResponseWriter)]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { (*said.Load())(w) }))
	f.Cleanup(srv.Close)
	a := newWholeApp(f, srv.URL, nil)
	f.Fuzz(func(t *testing.T, body []byte, how uint8, ctype, next string) {
		status := []int{200, 200, 200, 204, 301, 401, 404, 503}[how>>5]
		answer := func(w http.ResponseWriter) {
			w.Header()["Content-Type"] = []string{strings.Map(printable, ctype)}
			w.Header()["X-Next-Page"] = []string{strings.Map(printable, next)}
			w.WriteHeader(status)
			w.Write(body)
		}
		said.Store(&answer)
		key := a.callers()[refusedCallers+1]
		judge := func(what string, w *httptest.ResponseRecorder, took time.Duration) {
			if w.Code == 500 && status == 200 || took > 20*time.Second || strings.Contains(w.Body.String(), appSecret) && !strings.Contains(string(body), appSecret) {
				t.Errorf("%s when %d %q %q comes back: %d %.400s after %v", what, status, ctype, body, w.Code, w.Body, took)
			}
		}
		for i := range 4 {
			a.restore()
			path := readsOutside[(int(how)+i*7+len(body))%len(readsOutside)]
			start := time.Now()
			judge(path, a.send(key, "GET", path, "", strings.NewReader(""), 0), time.Since(start))
		}
		a.restore()
		c := writesOutside[(int(how)+len(body))%len(writesOutside)]
		text := strings.ReplaceAll(c[2], "OUTSIDE", srv.URL)
		start := time.Now()
		w := a.send(key, "POST", c[0], c[1], strings.NewReader(text), int64(len(text)))
		judge(c[0], w, time.Since(start))
	})
}

func TestEveryReaderWithEveryOddAnswer(t *testing.T) {
	var said atomic.Pointer[string]
	asked := atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(*said.Load()))
	}))
	defer srv.Close()
	a := newWholeApp(t, srv.URL, nil)
	key := a.callers()[refusedCallers+1]
	for _, text := range append(outsideAnswers, `{"x": "`+strings.Repeat("a", 9<<20)+`"}`) {
		said.Store(&text)
		for _, path := range readsOutside {
			a.restore()
			if w := a.send(key, "GET", path, "", strings.NewReader(""), 0); w.Code == 500 || strings.Contains(w.Body.String(), "try_again") {
				t.Errorf("%s when %.80q comes back: %d %.300s", path, text, w.Code, w.Body)
			}
		}
		for _, c := range writesOutside {
			a.restore()
			body := strings.ReplaceAll(c[2], "OUTSIDE", srv.URL)
			if w := a.send(key, "POST", c[0], c[1], strings.NewReader(body), int64(len(body))); w.Code == 500 || strings.Contains(w.Body.String(), "try_again") {
				t.Errorf("%s when %.80q comes back: %d %.300s", c[0], text, w.Code, w.Body)
			}
		}
	}
	if asked.Load() < 1500 {
		t.Fatalf("only %d answers were read", asked.Load())
	}
}
