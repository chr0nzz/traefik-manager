package agentsapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/authapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	callerKey = "tm_agents_key_0123456789abcdef"
	agentKey  = "agent-secret-key-1"
	password  = "Confirm-Pass-1"
)

type rig struct {
	dir  string
	api  *API
	gate *gate.Gate
	logs *safeBuffer
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newRig(t *testing.T, url string) *rig {
	t.Helper()
	r := &rig{dir: t.TempDir(), logs: &safeBuffer{}}
	sum := sha256.Sum256([]byte(callerKey))
	path := filepath.Join(r.dir, "manager.yml")
	os.WriteFile(path, []byte("setup_complete: true\nauth_enabled: true\npassword_hash: '$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS'\nsession_epoch: 2\n"+
		"api_keys:\n- {id: k1, name: t, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: x, created_at: '2025-12-01 10:00'}\n"), 0o600)
	env := map[string]string{"SETTINGS_PATH": path, "CONFIG_PATHS": filepath.Join(r.dir, "dynamic.yml"), "BACKUP_DIR": filepath.Join(r.dir, "backups"),
		"SECRET_KEY": "agents-secret-key-0123456789abcdef01"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	getenv := func(k string) string { return env[k] }
	lg := log.New(r.logs, "", 0)
	secrets := &auth.Secrets{ConfigDir: r.dir, Getenv: getenv, Logger: lg}
	store := &settings.Store{Path: path, Env: lookup, Secrets: secrets, Info: lg, Warn: lg, Error: lg}
	rates := &auth.RateStore{ConfigDir: r.dir}
	client := &reach.Client{Getter: &reach.HTTPGetter{Client: reach.NewHTTPClient(func(string) string { return "" })}}
	agents := agentstore.Open(path, secrets, lg, lg)
	r.api = &API{Settings: store, Agents: agents, Reach: client, Random: authapi.CryptoRandom{}, Limits: traefikctl.NewLimits(rates, lookup),
		Confirm: &authapi.API{Settings: store, Lookup: lookup}, Paths: configpaths.Env{Lookup: lookup, AppDir: r.dir}}
	if err := agents.Save([]agentstore.Agent{agentstore.New(yamlrt.Map{{Key: "id", Value: "a1"}, {Key: "name", Value: "edge"}, {Key: "url", Value: url}, {Key: "api_key", Value: agentKey}})}); err != nil {
		t.Fatal(err)
	}
	handlers := r.api.Handlers()
	for k, h := range (&routesapi.API{Settings: store, Reach: client, Lookup: lookup, AppDir: r.dir, Agents: agents}).Handlers() {
		handlers[k] = h
	}
	g, err := gate.New(gate.Config{AppDir: r.dir, SecretKey: []byte(env["SECRET_KEY"]), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t), Handlers: handlers, Rates: rates,
		Info: lg, Warn: lg, Error: lg})
	if err != nil {
		t.Fatal(err)
	}
	r.gate = g
	return r
}

func (r *rig) request(method, path, body, ctype string) *http.Request {
	req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:4242"
	req.Header.Set("X-Api-Key", callerKey)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	return req
}

func (r *rig) do(method, path, body string) *httptest.ResponseRecorder {
	ctype := ""
	if body != "" {
		ctype = "application/json"
	}
	w := httptest.NewRecorder()
	r.gate.ServeHTTP(w, r.request(method, path, body, ctype))
	return w
}

func echoAgent(t *testing.T, on func(w http.ResponseWriter, r *http.Request)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(on))
	t.Cleanup(srv.Close)
	return srv.URL
}

func okAnswer(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"ok": true}`)
}

func TestProxiedWritesTakeTheEditLock(t *testing.T) {
	calls := make(chan string, 10)
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			calls <- req.Method + " " + req.URL.Path
		}
		okAnswer(w)
	}))
	for _, path := range []string{"configs", "routes/x/raw", "restore/a.yml", "backup/git/restore/x", "Configs", "tls-options"} {
		unlock, ok := fileio.StrictEditLock(r.api.Settings.Path, "config:agent:a1")
		if !ok {
			t.Fatal("lock")
		}
		done := make(chan int, 1)
		go func() { done <- r.do("POST", "/api/agents/proxy/a1/"+path, `{"content": "x"}`).Code }()
		select {
		case c := <-calls:
			unlock()
			t.Fatalf("%s reached the agent while an edit held the lock", c)
		case <-time.After(150 * time.Millisecond):
		}
		if w := r.do("GET", "/api/agents/proxy/a1/configs", ""); w.Code != 200 {
			t.Errorf("a read waited for the lock: %d", w.Code)
		}
		if w := r.do("POST", "/api/agents/proxy/a1/crowdsec/decisions", `{}`); w.Code != 200 {
			t.Errorf("a write that changes no config waited: %d", w.Code)
		}
		<-calls
		unlock()
		if code := <-done; code != 200 {
			t.Errorf("%s: %d", path, code)
		}
		<-calls
	}
	if free, ok := fileio.StrictEditLock(r.api.Settings.Path, "config:agent:a1"); ok {
		free()
	}
}

func TestTheEditLockIsHeldWhileTheAgentWrites(t *testing.T) {
	var r *rig
	free := make(chan bool, 1)
	var helper sync.WaitGroup
	r = newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			okAnswer(w)
			return
		}
		got := make(chan struct{})
		helper.Add(1)
		go func() {
			defer helper.Done()
			if unlock, ok := fileio.StrictEditLock(r.api.Settings.Path, "config:agent:a1"); ok {
				unlock()
			}
			close(got)
		}()
		select {
		case <-got:
			free <- true
		case <-time.After(200 * time.Millisecond):
			free <- false
		}
		okAnswer(w)
	}))
	t.Cleanup(func() { helper.Wait() })
	if w := r.do("POST", "/api/agents/proxy/a1/configs", "{}"); w.Code != 200 || <-free {
		t.Fatalf("the edit lock was free while the agent wrote (%d)", w.Code)
	}
}

func TestThePushStartsAfterTheLockIsFree(t *testing.T) {
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, _ *http.Request) { okAnswer(w) }))
	pushed := make(chan bool, 1)
	r.api.AutoPush = func(string, string) {
		got := make(chan struct{})
		go func() {
			if unlock, ok := fileio.StrictEditLock(r.api.Settings.Path, "config:agent:a1"); ok {
				unlock()
			}
			close(got)
		}()
		select {
		case <-got:
			pushed <- true
		case <-time.After(time.Second):
			pushed <- false
		}
	}
	if w := r.do("POST", "/api/agents/proxy/a1/configs", "{}"); w.Code != 200 || !<-pushed {
		t.Fatalf("the push ran while the edit lock was held (%d)", w.Code)
	}
}

func TestBodyLimitOfTheProxy(t *testing.T) {
	got := make(chan int, 1)
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			okAnswer(w)
			return
		}
		b, _ := io.ReadAll(req.Body)
		got <- len(b)
		okAnswer(w)
	}))
	send := func(size int, key string, chunked bool) int {
		req := r.request("POST", "/api/agents/proxy/a1/configs", `{"content": "`+strings.Repeat("a", size)+`"}`, "application/json")
		req.Header.Set("X-Api-Key", key)
		if chunked {
			req.ContentLength = -1
		}
		w := httptest.NewRecorder()
		r.gate.ServeHTTP(w, req)
		return w.Code
	}
	for _, chunked := range []bool{false, true} {
		if code := send(3<<20, callerKey, chunked); code != 200 || <-got < 3<<20 {
			t.Errorf("3 MiB answered %d", code)
		}
		if code := send(maxProxyBody, callerKey, chunked); code != 413 {
			t.Errorf("a body over the limit answered %d", code)
		}
	}
	counted := &countingBody{left: 8 << 20}
	req := httptest.NewRequest("POST", "http://localhost/api/agents/proxy/a1/configs", counted)
	req.RemoteAddr, req.ContentLength = "127.0.0.1:4242", 8<<20
	req.Header.Set("Content-Type", "application/json")
	r.gate.ServeHTTP(httptest.NewRecorder(), req)
	if counted.read > 256<<10 {
		t.Errorf("%d bytes read for a caller that is not signed in", counted.read)
	}
}

type countingBody struct{ left, read int }

func (c *countingBody) Read(p []byte) (int, error) {
	if c.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), c.left)
	c.left -= n
	c.read += n
	return n, nil
}

func TestTheAgentKeyStaysWithTheAgent(t *testing.T) {
	other := make(chan http.Header, 5)
	elsewhere := echoAgent(t, func(w http.ResponseWriter, req *http.Request) { other <- req.Header; okAnswer(w) })
	var mu sync.Mutex
	var seen []http.Header
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		seen = append(seen, req.Header.Clone())
		mu.Unlock()
		if strings.Contains(req.URL.Path, "away") {
			http.Redirect(w, req, elsewhere+"/x", http.StatusTemporaryRedirect)
			return
		}
		okAnswer(w)
	}))
	for _, call := range [][2]string{{"GET", "proxy/a1/away"}, {"POST", "proxy/a1/away"}, {"GET", "proxy/a1/probe"}, {"GET", "a1/health"}, {"GET", "a1/routes"}, {"GET", "a1/cert-resolvers"}} {
		body := ""
		if call[0] == "POST" {
			body = "{}"
		}
		w := r.do(call[0], "/api/agents/"+call[1], body)
		if strings.Contains(w.Body.String(), agentKey) || strings.Contains(fmt.Sprint(w.Header()), agentKey) {
			t.Errorf("%v: the agent key is in the answer", call)
		}
	}
	if len(other) != 0 {
		t.Error("a redirect was followed")
	}
	if strings.Contains(r.logs.String(), agentKey) {
		t.Error("the agent key is in the log")
	}
	health := 0
	for _, h := range seen {
		if h.Get("X-Api-Key") == callerKey || h.Get("Cookie") != "" || h.Get("Authorization") != "" {
			t.Errorf("the caller's sign-in reached the agent: %v", h)
		}
		if h.Get("X-Api-Key") == "" {
			health++
		}
	}
	if health != 1 {
		t.Errorf("%d requests without the key, only the health check has none", health)
	}
}

func TestWrongAgentKeysAreLimited(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1")
	body := `{"url": "http://10.0.0.9", "current_api_key": "guess"}`
	for i := range 10 {
		if w := r.do("PUT", "/api/agents/a1", body); w.Code != 403 {
			t.Fatalf("try %d: %d", i, w.Code)
		}
	}
	w := r.do("PUT", "/api/agents/a1", body)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "Too many wrong agent API keys") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := r.do("PUT", "/api/agents/a1", `{"url": "http://10.0.0.9", "current_api_key": "`+agentKey+`"}`); w.Code != 429 {
		t.Errorf("the right key passes a used up limit: %d", w.Code)
	}
	if w := r.do("PUT", "/api/agents/a1", `{"name": "still works"}`); w.Code != 200 {
		t.Errorf("a change without a key is limited: %d", w.Code)
	}
}

func TestProxiedWriteOutlivesTheCaller(t *testing.T) {
	finished := make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		cancel()
		select {
		case <-req.Context().Done():
		case <-time.After(200 * time.Millisecond):
			finished <- struct{}{}
		}
		okAnswer(w)
	}))
	r.gate.ServeHTTP(httptest.NewRecorder(), r.request("POST", "/api/agents/proxy/a1/configs", "{}", "application/json").WithContext(ctx))
	select {
	case <-finished:
	default:
		t.Fatal("a closed connection stopped a write on the agent")
	}
}

func TestAPlainAgentBehindAnHTTPSURLNamesTheHandshake(t *testing.T) {
	plain := echoAgent(t, func(w http.ResponseWriter, _ *http.Request) { okAnswer(w) })
	r := newRig(t, "https://"+strings.TrimPrefix(plain, "http://"))
	for _, path := range []string{"a1/health", "a1/routes", "proxy/a1/probe"} {
		if w := r.do("GET", "/api/agents/"+path, ""); !strings.Contains(w.Body.String(), "TLS handshake failed (") || strings.Contains(w.Body.String(), "not trusted") {
			t.Errorf("%s: %s", path, w.Body)
		}
	}
}

func TestAnswersOverTheLimitAreRefused(t *testing.T) {
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		size := 9 << 20
		if strings.HasSuffix(req.URL.Path, "/huge") {
			size = maxProxyAnswer + 10
		}
		io.WriteString(w, `"`)
		w.Write(bytes.Repeat([]byte("a"), size))
		io.WriteString(w, `"`)
	}))
	if w := r.do("GET", "/api/agents/proxy/a1/big", ""); w.Code != 200 || w.Body.Len() < 9<<20 {
		t.Errorf("9 MiB answer: %d, %d bytes", w.Code, w.Body.Len())
	}
	if w := r.do("GET", "/api/agents/proxy/a1/huge", ""); w.Code != 502 || w.Body.Len() > 1000 {
		t.Errorf("answer over the limit: %d, %d bytes", w.Code, w.Body.Len())
	}
}

func TestStaticSavesGetTheHostWarnings(t *testing.T) {
	var asked []string
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, q *http.Request) { asked = append(asked, q.URL.Path); okAnswer(w) }))
	r.api.StaticWarnings = func(content string) ([]*i18n.Spec, bool) {
		if content == "a: 1" {
			return []*i18n.Spec{{ID: "careful"}}, true
		}
		return nil, content != "odd"
	}
	if w := r.do("POST", "/api/agents/proxy/a1/static", `{"content": "odd"}`); w.Body.String() != `{"ok": true}` || len(asked) != 1 {
		t.Fatalf("a text the host cannot check goes to the agent, which checks it: %d %s %v", w.Code, w.Body, asked)
	}
	if w := r.do("POST", "/api/agents/proxy/a1/static", `{"content": "a: 1"}`); w.Body.String() != `{"ok": true, "warnings": ["careful"]}` {
		t.Errorf("%s", w.Body)
	}
	if w := r.do("POST", "/api/agents/proxy/a1/static", `{"content": "b: 1"}`); w.Body.String() != `{"ok": true}` {
		t.Errorf("%s", w.Body)
	}
}

func TestDeleteTakesTheAgentLockAndItsClone(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1")
	removed := []string{}
	r.api.RemoveClone = func(_ context.Context, id string) error { removed = append(removed, id); return nil }
	unlock, _ := fileio.StrictEditLock(r.api.Settings.Path, "config:agent:a1")
	done := make(chan int, 1)
	go func() { done <- r.do("DELETE", "/api/agents/a1", `{"confirm_password": "`+password+`"}`).Code }()
	select {
	case code := <-done:
		unlock()
		t.Fatalf("deleted while an edit of the agent ran: %d", code)
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	if code := <-done; code != 200 || len(removed) != 1 || removed[0] != "a1" {
		t.Fatalf("%d, clones removed %v", code, removed)
	}
	if list, err := r.api.Agents.Load(); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
}

func TestEveryAgentChangeTakesTheStoreLock(t *testing.T) {
	conf := `"confirm_password": "` + password + `"`
	for name, call := range map[string][3]string{
		"create": {"POST", "/api/agents", `{"name": "n", "url": "http://h", ` + conf + `}`}, "update": {"PUT", "/api/agents/a1", `{"name": "n"}`},
		"rotate": {"POST", "/api/agents/a1/rotate-key", `{` + conf + `}`}, "delete": {"DELETE", "/api/agents/a1", `{` + conf + `}`},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, "http://127.0.0.1:1")
			unlock, ok := r.api.Agents.Lock()
			if !ok {
				t.Fatal("lock")
			}
			done := make(chan int, 1)
			go func() { done <- r.do(call[0], call[1], call[2]).Code }()
			select {
			case code := <-done:
				unlock()
				t.Fatalf("changed agents.yml while another writer held its lock: %d", code)
			case <-time.After(300 * time.Millisecond):
			}
			unlock()
			if code := <-done; code != 200 {
				t.Fatalf("%d", code)
			}
		})
	}
}

func TestParallelAgentChangesKeepEachOther(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1")
	var list []agentstore.Agent
	for i := range 12 {
		list = append(list, agentstore.New(yamlrt.Map{{Key: "id", Value: fmt.Sprintf("b%d", i)}, {Key: "name", Value: "old"}, {Key: "url", Value: "http://h"}}))
	}
	if err := r.api.Agents.Save(list); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := r.do("PUT", fmt.Sprintf("/api/agents/b%d", i), fmt.Sprintf(`{"name": "new%d"}`, i)); w.Code != 200 {
				t.Errorf("%d: %d %s", i, w.Code, w.Body)
			}
		}()
	}
	wg.Wait()
	got, err := r.api.Agents.Load()
	if err != nil || len(got) != 12 {
		t.Fatalf("%d agents, %v", len(got), err)
	}
	for i, a := range got {
		if a.Text("name") != fmt.Sprintf("new%d", i) {
			t.Errorf("b%d is named %s, its change was lost", i, a.Text("name"))
		}
	}
}

func startAgent(t *testing.T, config string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "agent")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = filepath.Join("..", "..", "contract", "agent-v1")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("agent build: %v\n%s", err, out)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	cmd := exec.Command(bin)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "TMA_API_KEY=" + agentKey, "TMA_PORT=" + port, "CONFIG_PATH=" + config, "BACKUP_DIR=" + t.TempDir(),
		"TRAEFIK_API_URL=http://127.0.0.1:1", "RESTART_METHOD=", "GIT_CONFIG_GLOBAL=/dev/null"}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	url := "http://127.0.0.1:" + port
	for range 100 {
		if resp, err := http.Get(url + "/health"); err == nil {
			resp.Body.Close()
			return url
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the agent did not start")
	return ""
}

const liveConfig = "http:\n  routers:\n    web: {rule: \"Host(`{{ env \"H\" }}`)\", service: web-service}\n    keep:\n      rule: Host(`k`)\n      service: {{ svc }}\n" +
	"  services:\n    web-service:\n      loadBalancer:\n        servers:\n          - url: '{{ url }}'\n# end {{ note }}\n"

func TestAgainstTheRealAgent(t *testing.T) {
	for _, single := range []bool{false, true} {
		t.Run(fmt.Sprintf("single=%v", single), func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "routes.yml")
			os.WriteFile(file, []byte(strings.TrimSuffix(liveConfig, "# end {{ note }}\n")), 0o644)
			place := dir
			if single {
				place = file
			}
			r := newRig(t, startAgent(t, place))
			read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
			form := func(path, body string) *httptest.ResponseRecorder {
				req := r.request("POST", path, body, "application/x-www-form-urlencoded")
				req.Header.Set("X-Requested-With", "fetch")
				w := httptest.NewRecorder()
				r.gate.ServeHTTP(w, req)
				return w
			}
			if w := r.do("GET", "/api/agents/a1/health", ""); !strings.Contains(w.Body.String(), `"ok":true`) {
				t.Fatalf("health %s", w.Body)
			}
			if w := r.do("GET", "/api/agents/a1/routes", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"name":"keep"`) {
				t.Fatalf("routes %d %s", w.Code, w.Body)
			}
			if w := r.do("POST", "/api/routes/routes.yml::web/toggle", `{"agent_id": "a1", "enable": false}`); w.Code != 200 {
				t.Fatalf("off %d %s", w.Code, w.Body)
			}
			if got := read("routes.yml"); strings.Contains(got, "web:") || !strings.Contains(got, "service: {{ svc }}\n") {
				t.Fatalf("after off\n%s", got)
			}
			if w := r.do("POST", "/api/routes/routes.yml::web/toggle", `{"agent_id": "a1", "enable": true}`); w.Code != 200 {
				t.Fatalf("on %d %s", w.Code, w.Body)
			}
			if w := form("/save", "serviceName=fresh&protocol=http&targetIp=10.0.0.9&targetPort=80&agent_id=a1"); w.Code != 200 {
				t.Fatalf("save %d %s", w.Code, w.Body)
			}
			where := "dynamic.yml"
			if single {
				where = "routes.yml"
			}
			if w := r.do("GET", "/api/manager/router-names?server=a1", ""); w.Body.String() != "[\"fresh\",\"keep\",\"web\"]\n" {
				t.Fatalf("names %s\n%s", w.Body, read("routes.yml"))
			}
			if !strings.Contains(read(where), "fresh:") {
				t.Fatalf("%s\n%s", where, read(where))
			}
			if w := form("/delete/web", "agent_id=a1"); w.Code != 200 || strings.Contains(read("routes.yml"), "web:") || !strings.Contains(read("routes.yml"), "keep:") {
				t.Fatalf("delete %d %s\n%s", w.Code, w.Body, read("routes.yml"))
			}
			var listed struct {
				Files []struct{ Name string } `json:"files"`
			}
			w := r.do("GET", "/api/agents/proxy/a1/configs", "")
			if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || len(listed.Files) == 0 {
				t.Fatalf("proxy %d %s", w.Code, w.Body)
			}
			if w := r.do("GET", "/api/agents/proxy/a1/nothing", ""); w.Code != 404 || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("missing %d %s", w.Code, w.Body)
			}
		})
	}
}

func heapPeak(t *testing.T, run func()) uint64 {
	t.Helper()
	old := debug.SetGCPercent(20)
	defer debug.SetGCPercent(old)
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	before, peak := m.HeapAlloc, uint64(0)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			var now runtime.MemStats
			runtime.ReadMemStats(&now)
			peak = max(peak, now.HeapAlloc)
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	run()
	close(stop)
	<-done
	return peak - min(peak, before)
}

func TestHostileAgentAnswersStaySmall(t *testing.T) {
	ones := func(n int) string { return strings.Repeat("1,", n/2) + "1" }
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(req.URL.Path, "/over"):
			io.WriteString(w, `{"restarted": true, "x": [`+ones(maxWriteAnswer)+`]}`)
		case strings.HasSuffix(req.URL.Path, "/within"):
			io.WriteString(w, `{"code": "x", "x": [`+ones(maxWriteAnswer-100)+`]}`)
		case req.URL.Path == "/health":
			io.WriteString(w, `{"version": "1", "x": [`+ones(7<<20)+`]}`)
		case req.URL.Path == "/api/static":
			body, _ := json.Marshal(map[string]string{"content": "certificatesResolvers: {le: {}}\nx: [" + ones(7<<20) + "]"})
			w.Write(body)
		default:
			io.WriteString(w, `{"http": [`+ones(7<<20)+`]}`)
		}
	}))
	for _, tc := range []struct {
		method, path, body, text string
		code                     int
	}{
		{"POST", "/api/agents/proxy/a1/over", "{}", "error", 502},
		{"POST", "/api/agents/proxy/a1/within", "{}", `"code"`, 200},
		{"GET", "/api/agents/a1/health", "", `"ok":false`, 200},
		{"GET", "/api/agents/a1/cert-resolvers", "", `"resolvers":[]`, 200},
	} {
		var w *httptest.ResponseRecorder
		peak := heapPeak(t, func() { w = r.do(tc.method, tc.path, tc.body) })
		if w.Code != tc.code || !strings.Contains(strings.ReplaceAll(w.Body.String(), ": ", ":"), tc.text) {
			t.Errorf("%s: %d %.200s", tc.path, w.Code, w.Body)
		}
		if peak > 120<<20 {
			t.Errorf("%s took %d MiB", tc.path, peak>>20)
		}
	}
}

func TestOnlyATopLevelRestartedCounts(t *testing.T) {
	for body, want := range map[string]bool{
		`{"restarted": true}`: true, `{"a": {"b": [1, {}]}, "restarted": true, "z": []}`: true, `{"restarted": false, "restarted": true}`: true,
		`{"restarted": true, "restarted": false}`: false, `{"a": {"restarted": true}}`: false, `{"a": "restarted"}`: false, `["restarted", true]`: false,
		`{"restarted": "true"}`: false, `{"restarted": [true]}`: false, `{"restarted": true`: false, `{"restarted": true} x`: false, ``: false,
	} {
		if topFlag([]byte(body), "restarted") != want {
			t.Errorf("%s: want %v", body, want)
		}
	}
}

func TestOddStatusLinesOfAnAgent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var status atomic.Value
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				http.ReadRequest(bufio.NewReader(conn))
				fmt.Fprintf(conn, "HTTP/1.1 %s Odd\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}", status.Load())
			}()
		}
	}()
	r := newRig(t, "http://"+ln.Addr().String())
	for code, want := range map[string]int{"000": 502, "042": 502, "101": 502, "600": 502, "999": 502, "200": 200, "418": 418, "599": 599} {
		status.Store(code)
		for _, method := range []string{"GET", "POST"} {
			w := r.do(method, "/api/agents/proxy/a1/probe", map[string]string{"POST": "{}"}[method])
			if w.Code != want {
				t.Errorf("%s with HTTP %s: %d %s", method, code, w.Code, w.Body)
			}
			if want == 502 && !strings.Contains(w.Body.String(), "answered HTTP") {
				t.Errorf("%s with HTTP %s: %s", method, code, w.Body)
			}
		}
	}
}

func TestAHangingAgentLeavesTheListSlotsFree(t *testing.T) {
	entered, release := make(chan struct{}, 8), make(chan struct{})
	r := newRig(t, echoAgent(t, func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		io.WriteString(w, `{"files": []}`)
	}))
	os.WriteFile(filepath.Join(r.dir, "dynamic.yml"), []byte("tls: {options: {a: {sniStrict: true}}}\n"), 0o644)
	asked := func() {
		t.Helper()
		select {
		case <-entered:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("a request waited for a slot before it asked the agent")
		}
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.do("GET", "/api/tls-options?server=a1", "")
		}()
		asked()
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- r.do("GET", "/api/tls-options", "") }()
	select {
	case w := <-done:
		if w.Code != 200 || !strings.Contains(w.Body.String(), "sniStrict") {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	case <-time.After(5 * time.Second):
		t.Error("the list of the Host waited for a hanging agent")
	}
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.do("GET", "/api/agents/a1/routes", "")
		}()
		asked()
	}
	if len(listSlots) != 0 {
		t.Errorf("%d slots taken while the agent hangs", len(listSlots))
	}
	close(release)
	wg.Wait()
}

func TestLoginsWithoutASchemeAreHiddenAndKept(t *testing.T) {
	r := newRig(t, "http://127.0.0.1:1")
	urls := map[string][2]string{"traefik_api_url": {"admin:TSECRET@traefik:8080", "***@traefik:8080"}, "crowdsec_lapi_url": {"tm:CSECRET@lapi:8080/x", "***@lapi:8080/x"},
		"git_backup_repo": {"GSECRET@git.test/r.git", "***@git.test/r.git"}}
	fields := yamlrt.Map{{Key: "id", Value: "a1"}, {Key: "name", Value: "edge"}, {Key: "url", Value: "http://127.0.0.1:1"}, {Key: "api_key", Value: agentKey},
		{Key: "traefik_api_password", Value: "TPASS"}, {Key: "crowdsec_api_key", Value: "CSKEY"}, {Key: "git_backup_token", Value: "GTOKEN"}}
	unchanged, edited := map[string]string{}, map[string]string{}
	for k, v := range urls {
		fields = append(fields, yamlrt.Item{Key: k, Value: v[0]})
		unchanged[k], edited[k] = v[1], v[1]+"x"
	}
	if err := r.api.Agents.Save([]agentstore.Agent{agentstore.New(fields)}); err != nil {
		t.Fatal(err)
	}
	list := r.do("GET", "/api/agents", "").Body.String()
	for k, v := range urls {
		if !strings.Contains(list, `"`+k+`":"`+v[1]+`"`) {
			t.Errorf("%s is not masked: %s", k, list)
		}
	}
	if strings.Contains(list, "SECRET") {
		t.Errorf("a login is shown: %s", list)
	}
	for k, v := range edited {
		if w := r.do("PUT", "/api/agents/a1", `{"`+k+`":"`+v+`"}`); w.Code != 400 || !strings.Contains(w.Body.String(), "Type the full URL") {
			t.Errorf("%s edited: %d %s", k, w.Code, w.Body)
		}
	}
	body, _ := json.Marshal(unchanged)
	if w := r.do("PUT", "/api/agents/a1", string(body)); w.Code != 200 || strings.Contains(w.Body.String(), "SECRET") {
		t.Fatalf("unchanged: %d %s", w.Code, w.Body)
	}
	kept := r.api.Agents.List()[0]
	for k, v := range urls {
		if kept.Text(k) != v[0] {
			t.Errorf("%s is now %q", k, kept.Text(k))
		}
	}
	for k, v := range map[string]string{"traefik_api_password": "TPASS", "crowdsec_api_key": "CSKEY", "git_backup_token": "GTOKEN"} {
		if kept.Text(k) != v {
			t.Errorf("%s is now %q", k, kept.Text(k))
		}
	}
}
