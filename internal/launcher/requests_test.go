package launcher

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/policy"
)

const (
	appKey    = "tm_requests_key_0123456789abcdef"
	appSecret = "SECRET-in-settings-0123456789"
	formType  = "application/x-www-form-urlencoded"
	jsonType  = "application/json"
)

type wholeApp struct {
	t     testing.TB
	dir   string
	gate  http.Handler
	parts goParts
	codec *auth.SessionCodec
	files map[string]string
	logs  bytes.Buffer
}

func newWholeApp(t testing.TB, outside string, more map[string]string) *wholeApp {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := &wholeApp{t: t, dir: dir, files: map[string]string{}}
	sum := sha256.Sum256([]byte(appKey))
	a.files["manager.yml"] = "setup_complete: true\nauth_enabled: true\npassword_hash: x\nsession_epoch: 3\ntraefik_api_url: '" + outside + "'\ntraefik_api_user: u\n" +
		"traefik_api_password: " + appSecret + "\ncrowdsec_lapi_url: '" + outside + "'\ncrowdsec_api_key: " + appSecret + "\nwebhook_password: " + appSecret + "\n" +
		"static_config_path: '" + filepath.Join(dir, "traefik.yml") + "'\napi_keys:\n- {id: k1, name: app, hash: 'sha256:" + hex.EncodeToString(sum[:]) + "', preview: tm_a}\n"
	a.files["dynamic.yml"] = "http:\n  routers:\n    web: {rule: Host(`w.test`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://10.0.0.1'}]}}\n  middlewares:\n    gzip: {compress: {}}\n"
	a.files["traefik.yml"] = "entryPoints: {web: {address: ':80'}}\n"
	a.files["agents.yml"] = `{"agents": [{"id": "a1", "name": "edge", "url": "` + outside + `", "api_key": "` + appSecret + `"}]}`
	for k, v := range more {
		a.files[k] = v
	}
	a.restore()
	for k, v := range map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml"), "CONFIG_PATHS": filepath.Join(dir, "dynamic.yml"), "BACKUP_DIR": filepath.Join(dir, "backups"),
		"TRAEFIK_API_URL": outside, "HTTPS_PROXY": "http://127.0.0.1:1", "HTTP_PROXY": "http://127.0.0.1:1", "NO_PROXY": "127.0.0.1", "DOCKER_HOST": "tcp://127.0.0.1:9"} {
		setenv(t, k, v)
	}
	for _, k := range []string{"AUTH_ENABLED", "OIDC_ENABLED", "ADMIN_PASSWORD", "TRUSTED_PROXIES", "BASE_PATH", "CONFIG_DIR", "CONFIG_PATH"} {
		setenv(t, k, "")
	}
	logger := log.New(&a.logs, "", 0)
	secret := []byte(strings.Repeat("k", 64))
	a.parts = goHandlers(&Config{AppDir: root}, logger)
	a.codec = auth.NewSessionCodec(secret)
	g, err := gate.New(gate.Config{AppDir: root, SecretKey: secret, Getenv: os.Getenv, Handlers: a.parts.handlers, Rates: a.parts.rates, Info: logger, Warn: logger, Error: logger})
	if err != nil {
		t.Fatal(err)
	}
	a.gate = g
	return a
}

func setenv(t testing.TB, k, v string) {
	old, had := os.LookupEnv(k)
	os.Setenv(k, v)
	t.Cleanup(func() {
		if had {
			os.Setenv(k, old)
		} else {
			os.Unsetenv(k)
		}
	})
}

func (a *wholeApp) restore() {
	os.Remove(filepath.Join(a.dir, auth.RateStoreFile))
	for name, text := range a.files {
		path := filepath.Join(a.dir, name)
		if now, err := os.ReadFile(path); err != nil || string(now) != text {
			os.WriteFile(path, []byte(text), 0o600)
		}
	}
}

func (a *wholeApp) unchanged() string {
	for name, text := range a.files {
		if now, _ := os.ReadFile(filepath.Join(a.dir, name)); string(now) != text {
			return name
		}
	}
	return ""
}

func (a *wholeApp) cookie(s auth.Session) string {
	v, err := a.codec.Encode(s, time.Now())
	if err != nil {
		a.t.Fatal(err)
	}
	return v
}

type appCaller struct {
	name    string
	session auth.Session
	header  map[string]string
}

func (a *wholeApp) callers() []appCaller {
	now, token := float64(time.Now().Unix()), strings.Repeat("c", 64)
	signed := func(more ...any) auth.Session {
		s := auth.Session{"authenticated": true, "epoch": 3, "last_active": now, "csrf_token": token}
		for i := 0; i < len(more); i += 2 {
			s[more[i].(string)] = more[i+1]
		}
		return s
	}
	csrf := map[string]string{"X-CSRF-Token": token}
	return []appCaller{
		{"nobody", nil, nil},
		{"wrong key", nil, map[string]string{"X-Api-Key": "tm_wrong"}},
		{"session without token", signed(), nil},
		{"session with a wrong token", signed(), map[string]string{"X-CSRF-Token": strings.Repeat("d", 64)}},
		{"session from before a password change", signed("epoch", 2), csrf},
		{"idle session", signed("last_active", 1.0), csrf},
		{"visitor", auth.Session{"csrf_token": token}, csrf},
		{"session", signed(), csrf},
		{"key", nil, map[string]string{"X-Api-Key": appKey}},
	}
}

const refusedCallers = 7

func (a *wholeApp) send(c appCaller, method, target, ctype string, body io.Reader, length int64) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost/", body)
	if u, err := url.ParseRequestURI(target); err == nil {
		r.URL, r.RequestURI = u, target
	} else {
		return nil
	}
	r.ContentLength = length
	r.RemoteAddr = "192.0.2.10:4242"
	r.Header.Set("X-Requested-With", "fetch")
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	for k, v := range c.header {
		r.Header.Set(k, v)
	}
	if c.session != nil {
		r.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: a.cookie(c.session)})
	}
	w := httptest.NewRecorder()
	a.gate.ServeHTTP(w, r)
	return w
}

func rulePath(rule string) string {
	return ruleVar.ReplaceAllStringFunc(rule, func(m string) string {
		if strings.HasPrefix(m, "<int:") {
			return "1"
		}
		return "a1"
	})
}

var oddBodies = []struct{ name, ctype, body string }{
	{"list", jsonType, `[1]`}, {"text", jsonType, `"x"`}, {"number", jsonType, `5`}, {"true", jsonType, `true`}, {"null", jsonType, `null`}, {"empty", jsonType, ``}, {"broken", jsonType, `{"a": `},
	{"NaN", jsonType, `{"a": NaN}`}, {"Infinity", jsonType, `{"a": -Infinity}`}, {"too large a float", jsonType, `{"a": 1e999}`}, {"lone surrogate", jsonType, `{"a": "\ud800"}`},
	{"trailing", jsonType, `{} {}`}, {"BOM", jsonType, "\xef\xbb\xbf[1]"}, {"UTF-16", jsonType, "\xff\xfe[\x00]\x00"}, {"not UTF-8", jsonType, "{\"a\": \"\xff\"}"},
	{"deep", jsonType, strings.Repeat(`{"a":`, 3000) + "1" + strings.Repeat("}", 3000)}, {"token of another type", jsonType, `{"csrf_token": {"a": 1}}`}, {"token twice", jsonType, `{"csrf_token": "x", "csrf_token": 5}`},
	{"big integer", jsonType, `{"id": 99999999999999999999999, "interval": 99999999999999999999999, "server": 99999999999999999999999}`},
	{"cut form", "multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\"csrf_token\"\r\n\r\nx"}, {"no boundary", "multipart/form-data", "x"},
	{"form not UTF-8", formType, "a=\xff"}, {"form with a token not ASCII", formType, "csrf_token=%C3%A9"},
	{"large", jsonType, `{"a": "` + strings.Repeat("x", 17<<20) + `"}`}, {"large form", formType, "a=" + strings.Repeat("x", 2<<20)},
}

func TestRefusedCallersAreRefusedBeforeTheBodyIsJudged(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	refused, asked := 0, 0
	for _, p := range policy.Default().All() {
		if a.parts.handlers[p.Endpoint] == nil || p.Method == "GET" || !p.Has(policy.Login) || p.Endpoint == "force_change_password" {
			continue
		}
		path := rulePath(p.Rule)
		for _, c := range a.callers()[:refusedCallers] {
			a.restore()
			plain := a.send(c, p.Method, path, jsonType, strings.NewReader("{}"), 2)
			if plain.Code != 401 && plain.Code != 403 && plain.Code != 302 {
				t.Errorf("%s %s as %s: %d", p.Method, path, c.name, plain.Code)
				continue
			}
			for _, b := range oddBodies {
				for _, length := range []int64{int64(len(b.body)), -1} {
					a.restore()
					body := &countedReader{r: strings.NewReader(b.body)}
					w := a.send(c, p.Method, path, b.ctype, body, length)
					asked++
					if w.Code != plain.Code && w.Code != 403 {
						t.Fatalf("%s %s as %s with %s: %d %.200s, %d without", p.Method, path, c.name, b.name, w.Code, w.Body, plain.Code)
					}
					if body.n > 1<<20+128<<10 {
						t.Fatalf("%s %s as %s with %s: %d bytes were read for somebody who is refused", p.Method, path, c.name, b.name, body.n)
					}
					refused++
				}
			}
			if name := a.unchanged(); name != "" {
				t.Fatalf("%s %s as %s changed %s", p.Method, path, c.name, name)
			}
		}
	}
	t.Logf("%d refusals, %d requests", refused, asked)
	if refused < 20000 {
		t.Fatal("too few requests")
	}
}

type countedReader struct {
	r io.Reader
	n int
}

func (c *countedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func TestNoOddBodyIsAServerError(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	counts := map[int]int{}
	for _, p := range policy.Default().All() {
		if a.parts.handlers[p.Endpoint] == nil || p.Method == "GET" || p.Endpoint == "api_geoip_update" || p.Endpoint == "api_static_restart" {
			continue
		}
		for _, c := range a.callers()[refusedCallers:] {
			for _, b := range oddBodies {
				a.restore()
				w := a.send(c, p.Method, rulePath(p.Rule), b.ctype, strings.NewReader(b.body), int64(len(b.body)))
				counts[w.Code]++
				if w.Code == 500 && p.Endpoint != "api_cs_unban" || strings.Contains(w.Body.String(), gate.CodeTryAgain) {
					t.Errorf("%s %s as %s with %s: %d %.300s", p.Method, p.Rule, c.name, b.name, w.Code, w.Body)
				}
				if strings.Contains(w.Body.String(), appSecret) {
					t.Errorf("%s %s with %s: a secret is in the answer", p.Method, p.Rule, b.name)
				}
			}
		}
	}
	if strings.Contains(a.logs.String(), appSecret) {
		t.Error("a secret is in the log")
	}
	t.Logf("%v", counts)
}

func form(fields ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(fields); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(fields[i]) + "=" + url.QueryEscape(fields[i+1]))
	}
	return b.String()
}

func TestTheFormsOfTheAppsWork(t *testing.T) {
	for _, lang := range []string{"", "?lang=pt-BR"} {
		a := newWholeApp(t, "http://127.0.0.1:1", nil)
		key := a.callers()[refusedCallers+1]
		post := func(path, ctype, body, want string) string {
			t.Helper()
			w := a.send(key, "POST", path+lang, ctype, strings.NewReader(body), int64(len(body)))
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"ok":true`) {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
			now, _ := os.ReadFile(filepath.Join(a.dir, "dynamic.yml"))
			if want != "" && !strings.Contains(string(now), want) {
				t.Fatalf("%s: %q is not in\n%s", path, want, now)
			}
			return string(now)
		}
		route := []string{"serviceName", "caf\u00e9 app", "protocol", "http", "isEdit", "false", "originalId", "", "configFile", "dynamic.yml", "agent_id", "", "targetIp", "10.0.0.5", "targetIp", "", "targetIp", "",
			"targetPort", "8080", "targetPort", "", "targetPort", "", "entryPoints", "websecure", "entryPoints", "", "certResolver", "__disabled__", "certResolver", "", "subdomain", "", "httpRule",
			"Host(`a.test`) && PathPrefix(`/x;y`)", "middlewares", "gzip", "scheme", "http", "passHostHeader", "true", "insecureSkipVerify", "false", "tlsOptionsProfile", "",
			"streamingPresetPresent", "true", "streamingPresetEnabled", "false", "headersPresetPresent", "true", "headersPresetEnabled", "false", "headersPresetCustom", "false",
			"backendsJsonHttp", `{"servers":[{"scheme":"http","host":"10.0.0.5","port":"8080"},{"scheme":"http","host":"10.0.0.6","port":"8080"}]}`}
		saved := post("/save", formType, form(route...), "http://10.0.0.6:8080")
		if !strings.Contains(saved, "PathPrefix(`/x;y`)") {
			t.Fatalf("the rule is cut:\n%s", saved)
		}
		ios := strings.ReplaceAll(form("serviceName", "tcp-app", "protocol", "tcp", "isEdit", "false", "configFile", "dynamic.yml", "agent_id", "", "targetIp", "", "targetIp", "10.0.0.7", "targetPort", "", "targetPort", "22",
			"tcpRule", "HostSNI(`*`)", "useTls", "false", "backendsJsonTcp", `{"servers":[{"host":"10.0.0.7","port":"22"}]}`), "+", "%20")
		post("/save", formType, ios, "10.0.0.7:22")
		post("/save-middleware", formType, form("middlewareName", "limit", "middlewareContent", "rateLimit:\n  average: 5\n", "mwProtocol", "http", "isMwEdit", "false", "originalMwId", "",
			"originalMwProtocol", "http", "configFile", "dynamic.yml", "agent_id", ""), "average: 5")
		if now := post("/delete-middleware/limit", formType, form("configFile", "dynamic.yml", "agent_id", "", "force", "true"), ""); strings.Contains(now, "limit:") {
			t.Fatalf("not deleted:\n%s", now)
		}
		post("/api/routes/web/toggle", jsonType, `{"enable":false,"agent_id":""}`, "")
		post("/api/routes/web/toggle", jsonType, `{"enable":true,"agent_id":""}`, "web:")
		post("/api/routes/dynamic.yml%3A%3Aweb/toggle", jsonType, `{"enable":false,"agent_id":""}`, "")
		if now := post("/delete/caf%C3%A9%20app", formType, form("configFile", "dynamic.yml", "agent_id", ""), ""); strings.Contains(now, "PathPrefix") {
			t.Fatalf("not deleted:\n%s", now)
		}
	}
}

func TestBrowserFormsWork(t *testing.T) {
	a := newWholeApp(t, "http://127.0.0.1:1", nil)
	session := a.callers()[refusedCallers]
	session.header = nil
	var b strings.Builder
	for _, f := range [][2]string{{"csrf_token", strings.Repeat("c", 64)}, {"middlewareName", "caf\u00e9"}, {"middlewareContent", "headers:\r\n  customResponseHeaders:\r\n    X-A: \"" + strings.Repeat("\u00e9", 60_000) + "\"\r\n"},
		{"configFile", "dynamic.yml"}} {
		fmt.Fprintf(&b, "------WebKitFormBoundaryAbC123\r\nContent-Disposition: form-data; name=\"%s\"\r\n\r\n%s\r\n", f[0], f[1])
	}
	b.WriteString("------WebKitFormBoundaryAbC123--\r\n")
	w := a.send(session, "POST", "/save-middleware", "multipart/form-data; boundary=----WebKitFormBoundaryAbC123", strings.NewReader(b.String()), int64(b.Len()))
	if now, _ := os.ReadFile(filepath.Join(a.dir, "dynamic.yml")); w.Code != 200 || !strings.Contains(string(now), strings.Repeat("\u00e9", 100)) {
		t.Fatalf("%d %.300s", w.Code, w.Body)
	}
}
