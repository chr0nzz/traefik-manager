package certsapi

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const apiKey = "tm_certs_key_0123456789abcdef"

type rig struct {
	dir, store string
	env        map[string]string
	api        *API
	gate       *gate.Gate
	docker     *httptest.Server
	restarts   int
	onRestart  func(r *http.Request)
	mu         sync.Mutex
}

func newRig(t *testing.T, mains ...string) *rig {
	t.Helper()
	h := &rig{dir: t.TempDir()}
	h.docker = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			io.WriteString(w, `{"ApiVersion":"1.44"}`)
			return
		}
		h.mu.Lock()
		h.restarts++
		on := h.onRestart
		h.mu.Unlock()
		if on != nil {
			on(r)
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(h.docker.Close)
	h.store = filepath.Join(h.dir, "le", "acme.json")
	os.MkdirAll(filepath.Dir(h.store), 0o755)
	h.write(t, h.store, mains...)
	os.WriteFile(filepath.Join(h.dir, "dynamic.yml"), []byte("http:\n  routers: {}\n"), 0o600)
	sum := sha256.Sum256([]byte(apiKey))
	os.WriteFile(filepath.Join(h.dir, "manager.yml"), []byte("setup_complete: true\nauth_enabled: true\npassword_hash: x\ntraefik_api_url: http://127.0.0.1:1\n"+
		"api_keys:\n- {id: k1, name: certs, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_certs, created_at: '2025-12-01 10:00'}\n"), 0o600)
	h.env = map[string]string{"SETTINGS_PATH": filepath.Join(h.dir, "manager.yml"), "CONFIG_PATHS": filepath.Join(h.dir, "dynamic.yml"),
		"BACKUP_DIR": filepath.Join(h.dir, "backups"), "ACME_JSON_PATH": h.store, "DOCKER_HOST": "tcp://" + h.docker.Listener.Addr().String(),
		"SECRET_KEY": "certs-secret-key-0123456789abcdef012", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	return h
}

func (h *rig) start(t *testing.T) *rig {
	t.Helper()
	lookup := func(k string) (string, bool) { v, ok := h.env[k]; return v, ok }
	getenv := func(k string) string { return h.env[k] }
	loc := viewtest.LocaleDir(t)
	store := &settings.Store{Path: h.env["SETTINGS_PATH"], Env: lookup, Secrets: &auth.Secrets{ConfigDir: h.dir, Getenv: getenv}, Catalogs: i18n.Load(loc)}
	rates := &auth.RateStore{ConfigDir: h.dir}
	notes := &notify.Store{Path: filepath.Join(h.dir, "notifications.yml"), Settings: store, Catalogs: store.Catalogs, Async: func(f func()) {}}
	h.api = &API{Settings: store, Paths: &settings.Paths{Store: store, AppDir: h.dir}, Notify: notes,
		Routes:  &routesapi.API{Settings: store, Reach: reach.Default(), Lookup: lookup, AppDir: h.dir, Notify: notes},
		Control: &traefikctl.Control{Lookup: lookup, AppDir: h.dir}, Limits: traefikctl.NewLimits(rates, lookup)}
	g, err := gate.New(gate.Config{AppDir: h.dir, SecretKey: []byte(h.env["SECRET_KEY"]), Getenv: getenv, LocaleDir: loc, Handlers: h.api.Handlers(), Rates: rates})
	if err != nil {
		t.Fatal(err)
	}
	h.gate = g
	return h
}

func (h *rig) write(t *testing.T, path string, mains ...string) {
	t.Helper()
	certs := []any{}
	for _, m := range mains {
		certs = append(certs, map[string]any{"domain": map[string]any{"main": m}, "certificate": "C", "key": "S0VZ"})
	}
	b, _ := json.Marshal(map[string]any{"le": map[string]any{"Certificates": certs}})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h *rig) mains(t *testing.T) string {
	t.Helper()
	l := acmestore.List([]string{h.store}, func(p string) string { return p }, nil)
	if len(l.Errors) > 0 {
		t.Fatalf("%v", l)
	}
	var out []string
	for _, c := range l.Certs {
		out = append(out, c["main"].(string))
	}
	return strings.Join(out, " ")
}

func (h *rig) do(ctx context.Context, method, path string, body any) *httptest.ResponseRecorder {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequestWithContext(ctx, method, "http://localhost"+path, bytes.NewReader(raw))
	r.RemoteAddr = "127.0.0.1:4242"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Api-Key", apiKey)
	w := httptest.NewRecorder()
	h.gate.ServeHTTP(w, r)
	return w
}

func pick(mains ...string) map[string]any {
	certs := []any{}
	for _, m := range mains {
		certs = append(certs, map[string]any{"resolver": "le", "main": m})
	}
	return map[string]any{"certs": certs}
}

func TestOddTLSCertificateEntriesAreSkipped(t *testing.T) {
	h := newRig(t, "a.test").start(t)
	fifo := filepath.Join(h.dir, "cert.pem")
	syscall.Mkfifo(fifo, 0o600)
	for _, text := range []string{"tls: [1]\n", "tls:\n  certificates: abc\n", "tls:\n  certificates: [abc, 5, null, [x]]\n", "tls:\n  certificates: {a: b}\n",
		"tls:\n  certificates:\n    - certFile: " + fifo + "\n", "tls:\n  certificates:\n    - certFile: /dev/zero\n", "tls:\n  certificates:\n    - certFile: 5\n"} {
		os.WriteFile(h.env["CONFIG_PATHS"], []byte(text), 0o600)
		for _, path := range []string{"/api/traefik/certs", "/api/certs/usage"} {
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- h.do(context.Background(), "GET", path, nil) }()
			select {
			case w := <-done:
				if w.Code != 200 || strings.Count(w.Body.String(), `"main"`) != 1 {
					t.Errorf("%s with %q: %d %s", path, text, w.Code, w.Body.String())
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s blocks on %q", path, text)
			}
		}
	}
}

func TestABrokenConfigFileIsNamedAndTheCertificatesAreShown(t *testing.T) {
	h := newRig(t, "a.test", "b.test")
	good := filepath.Join(h.dir, "good.yml")
	os.WriteFile(good, []byte("tls:\n  certificates:\n    - certFile: "+filepath.Join(h.dir, "file.pem")+"\n"), 0o600)
	os.WriteFile(filepath.Join(h.dir, "file.pem"), []byte("x"), 0o600)
	h.env["CONFIG_PATHS"] += "," + good
	traefik := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "[]")
	}))
	defer traefik.Close()
	settingsFile, _ := os.ReadFile(h.env["SETTINGS_PATH"])
	os.WriteFile(h.env["SETTINGS_PATH"], bytes.Replace(settingsFile, []byte("http://127.0.0.1:1"), []byte(traefik.URL), 1), 0o600)
	h.start(t)
	for text, reason := range map[string]string{"http: [\n": "line", "a: 1\na: 2\n": "", "tls: [1]\n": "tls is not a map", "- a\n": "not a map", "a: \xff\n": "Could not read this file"} {
		os.WriteFile(filepath.Join(h.dir, "dynamic.yml"), []byte(text), 0o600)
		var list struct {
			Certs        []map[string]any
			ConfigErrors []struct{ File, Error string }
		}
		w := h.do(context.Background(), "GET", "/api/traefik/certs", nil)
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 || len(list.Certs) != 3 || strings.Contains(w.Body.String(), "nothing was saved") {
			t.Fatalf("%q: %d %s", text, w.Code, w.Body)
		}
		if len(list.ConfigErrors) != 1 || list.ConfigErrors[0].File != "dynamic.yml" || list.ConfigErrors[0].Error == "" || !strings.Contains(list.ConfigErrors[0].Error, reason) {
			t.Errorf("%q: %+v", text, list.ConfigErrors)
		}
		var usage struct {
			Certs       []map[string]any
			UnusedKnown bool `json:"unused_known"`
		}
		w = h.do(context.Background(), "GET", "/api/certs/usage", nil)
		if err := json.Unmarshal(w.Body.Bytes(), &usage); err != nil || w.Code != 200 || len(usage.Certs) != 3 || usage.UnusedKnown {
			t.Errorf("%q: %d %s", text, w.Code, w.Body)
		}
		for _, cert := range usage.Certs {
			if cert["unused"] != false {
				t.Errorf("%q: called unused beside a broken file: %v", text, cert)
			}
		}
	}
	os.WriteFile(filepath.Join(h.dir, "dynamic.yml"), []byte("http: [1]\n"), 0o600)
	os.WriteFile(filepath.Join(h.dir, "dynamic.yml"), []byte("http: {}\n"), 0o600)
	if w := h.do(context.Background(), "GET", "/api/certs/usage", nil); !strings.Contains(w.Body.String(), `"unused_known":true`) {
		t.Errorf("whole files and routers, and still not known: %s", w.Body)
	}
	os.WriteFile(filepath.Join(h.dir, "dynamic.yml"), []byte("http: [1]\n"), 0o600)
	if w := h.do(context.Background(), "GET", "/api/traefik/certs", nil); w.Code != 200 || strings.Contains(w.Body.String(), "configErrors") {
		t.Errorf("a section without certificates: %d %s", w.Code, w.Body)
	}
}

func TestOddDomainDoesNotBreakRemoval(t *testing.T) {
	h := newRig(t).start(t)
	os.WriteFile(h.store, []byte(`{"le":{"Certificates":[{"domain":"a.test"},{"domain":["a.test"]},{"domain":{"main":["a.test"]}},{"domain":{"main":"a.test"}}]}}`), 0o600)
	w := h.do(context.Background(), "POST", "/api/certs/delete", pick("a.test"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"removed":1`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	raw, _ := os.ReadFile(h.store)
	var v map[string]map[string][]any
	if json.Unmarshal(raw, &v) != nil || len(v["le"]["Certificates"]) != 3 {
		t.Fatalf("%s", raw)
	}
}

func TestRemovalFinishesWhenTheBrowserLeaves(t *testing.T) {
	h := newRig(t, "a.test", "b.test")
	ctx, leave := context.WithCancel(context.Background())
	cut := false
	h.onRestart = func(r *http.Request) {
		leave()
		select {
		case <-r.Context().Done():
			cut = true
		case <-time.After(200 * time.Millisecond):
		}
	}
	h.start(t)
	w := h.do(ctx, "POST", "/api/certs/delete", pick("a.test"))
	if cut || h.restarts != 1 || !strings.Contains(w.Body.String(), `"restarted":true`) || h.mains(t) != "b.test" {
		t.Fatalf("cut off %v, %d restarts, %s", cut, h.restarts, w.Body.String())
	}
}

func TestAgentRemovalFinishesWhenTheBrowserLeaves(t *testing.T) {
	h := newRig(t, "a.test")
	ctx, leave := context.WithCancel(context.Background())
	cut, body, key := false, "", ""
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body, key = r.Method+" "+r.URL.Path+" "+string(b), r.Header.Get("X-Api-Key")
		leave()
		select {
		case <-r.Context().Done():
			cut = true
		case <-time.After(200 * time.Millisecond):
		}
		io.WriteString(w, `{"ok":true,"restarted":true}`)
	}))
	defer agent.Close()
	os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte("agents:\n- {id: a1, name: edge, url: '"+agent.URL+"', api_key: k1}\n"), 0o600)
	h.start(t)
	req := pick("a.test")
	req["server"] = "a1"
	w := h.do(ctx, "POST", "/api/certs/delete", req)
	if cut || w.Code != 200 || key != "k1" || body != `POST /api/traefik/certs/delete {"certs": [{"resolver": "le", "main": "a.test"}]}` {
		t.Fatalf("cut off %v, %d %s, agent got %s with key %q", cut, w.Code, w.Body.String(), body, key)
	}
	if h.mains(t) != "a.test" || h.restarts != 0 {
		t.Fatal("the host store was touched for an agent")
	}
}

func TestRestartBudgetComesFirst(t *testing.T) {
	h := newRig(t, "a", "b", "c", "d")
	h.env["RESTART_LIMIT"] = "2 per hour"
	h.start(t)
	for i, want := range []int{200, 200, 429} {
		if w := h.do(context.Background(), "POST", "/api/certs/delete", pick(string(rune('a'+i)))); w.Code != want {
			t.Fatalf("removal %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if h.mains(t) != "c d" || h.restarts != 2 {
		t.Fatalf("a refused removal changed the store: %s, %d restarts", h.mains(t), h.restarts)
	}
	for range 5 {
		if w := h.do(context.Background(), "POST", "/api/certs/delete", pick("nope")); w.Code != 429 {
			t.Fatalf("%d", w.Code)
		}
	}
}

func TestLargeStoresAreNamedAndNotEdited(t *testing.T) {
	h := newRig(t, "a").start(t)
	os.Truncate(h.store, acmestore.MaxStoreBytes+1)
	if w := h.do(context.Background(), "GET", "/api/traefik/certs", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "acme.json: it is too large to be shown") {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	if w := h.do(context.Background(), "GET", "/api/certs/usage", nil); w.Code != 200 {
		t.Errorf("usage: %d", w.Code)
	}
	if w := h.do(context.Background(), "POST", "/api/certs/delete", pick("a")); w.Code != 409 || !strings.Contains(w.Body.String(), "acme.json is too large") {
		t.Errorf("delete: %d %s", w.Code, w.Body)
	}
}

func TestCorpusHoldsNoPrivateKeyInAnswersOrLogs(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "views.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	var v struct {
		Cases []struct {
			Request  string            `json:"request"`
			RespBody string            `json:"resp_body"`
			Logs     [][2]string       `json:"logs"`
			After    map[string]string `json:"after_tree"`
			Files    map[string]string `json:"files"`
		} `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	stores := 0
	for _, c := range v.Cases {
		text := c.RespBody + fmt.Sprint(c.Logs) + c.Files["notifications.yml"]
		if strings.Contains(text, "S0VZ") || strings.Contains(text, "UFJJVkFURQ") {
			t.Errorf("%s shows a private key", c.Request)
		}
		for name, body := range c.After {
			if strings.HasPrefix(name, "backups/") && strings.HasSuffix(name, ".bak") && strings.Contains(body, "S0VZ") {
				if stores++; !strings.HasPrefix(body, "600:") {
					t.Errorf("%s: backup %s is not private", c.Request, name)
				}
			}
		}
	}
	if stores < 50 {
		t.Fatalf("only %d backups seen", stores)
	}
}

type v1Side struct {
	in  io.WriteCloser
	out *bufio.Scanner
}

func (h *rig) v1(t *testing.T) *v1Side {
	t.Helper()
	py := os.Getenv("TM_PYTHON")
	if py == "" {
		py = "python3"
	}
	if exec.Command(py, "-c", "import ruamel.yaml, flask_babel, docker").Run() != nil {
		if os.Getenv("TM_PYTHON") != "" {
			t.Fatalf("TM_PYTHON=%s cannot run v1", py)
		}
		t.Skip("no Python with the v1 requirements (set TM_PYTHON)")
	}
	cmd := exec.Command(py, filepath.Join("testdata", "v1_side.py"))
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+filepath.Join(h.dir, "gitconfig"))
	for k, v := range h.env {
		if k != "DOCKER_HOST" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	var errs bytes.Buffer
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	s := &v1Side{in: in, out: bufio.NewScanner(out)}
	if got := s.read(); got != "ready" {
		t.Fatalf("v1 said %q: %s", got, errs.String())
	}
	return s
}

func (s *v1Side) read() string {
	for s.out.Scan() {
		if line := s.out.Text(); !strings.Contains(line, "[traefik-manager]") {
			return line
		}
	}
	return ""
}

func (s *v1Side) ask(line string) string {
	io.WriteString(s.in, line+"\n")
	return s.read()
}

func TestRemovalsOfGoAndV1BothLand(t *testing.T) {
	var mains []string
	for i := range 25 {
		mains = append(mains, fmt.Sprint("py", i), fmt.Sprint("go", i))
	}
	h := newRig(t, append(mains, "keep")...)
	h.env["RESTART_LIMIT"], h.env["RESTART_TOTAL_LIMIT"] = "off", "off"
	h.start(t)
	tick := int64(1_700_000_000)
	h.api.Now = func() time.Time { tick++; return time.Unix(tick, 0) }
	py := h.v1(t)
	os.MkdirAll(h.env["BACKUP_DIR"], 0o755)
	io.WriteString(py.in, "remove "+h.store+" py 3\n")
	for i := range 25 {
		if w := h.do(context.Background(), "POST", "/api/certs/delete", pick(fmt.Sprint("go", i))); w.Code != 200 {
			t.Fatalf("%d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if got := py.read(); got != "removed 3" {
		t.Fatalf("v1 %s", got)
	}
	left := strings.Fields(h.mains(t))
	if len(left) != 23 || left[len(left)-1] != "keep" || strings.Contains(strings.Join(left, " "), "go") {
		t.Fatalf("%v", left)
	}
}

func TestRestartLimitIsSharedWithV1(t *testing.T) {
	h := newRig(t, "a", "b", "c").start(t)
	py := h.v1(t)
	remove := func(m string) int { return h.do(context.Background(), "POST", "/api/certs/delete", pick(m)).Code }
	if a, b := py.ask("take 127.0.0.1 host"), py.ask("take 127.0.0.1 host"); a != "take ok" || b != "take ok" {
		t.Fatalf("%s %s", a, b)
	}
	if remove("a") != 200 || remove("b") != 429 {
		t.Fatal("Go does not count restarts of v1")
	}
	if got := py.ask("take 127.0.0.1 host"); got != "take refused" {
		t.Fatalf("v1 does not count restarts of Go: %s", got)
	}
	if py.ask("release") != "released" || remove("nope") != 404 || remove("b") != 200 || remove("c") != 429 {
		t.Fatal("a restart v1 gave back is still counted")
	}
	slot, _ := h.api.Limits.Take("127.0.0.9", traefikctl.HostScope, float64(time.Now().Unix()))
	for range 2 {
		py.ask("take 127.0.0.9 host")
	}
	if py.ask("take 127.0.0.9 host") != "take refused" {
		t.Fatal("not refused")
	}
	h.api.Limits.GiveBack(slot)
	if py.ask("take 127.0.0.9 host") != "take ok" {
		t.Fatal("a restart Go gave back is still counted by v1")
	}
}
