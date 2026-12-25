package agentrole

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

type dockerAPI struct {
	mu      sync.Mutex
	seen    []string
	agents  map[string]bool
	inspect int
	restart int
	list    int
}

func (d *dockerAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen = append(d.seen, r.Method+" "+r.RequestURI)
	if d.agents == nil {
		d.agents = map[string]bool{}
	}
	d.agents[r.UserAgent()] = true
	switch {
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/restart"):
		w.WriteHeader(d.restart)
	case r.Method == "GET" && r.URL.Path == "/containers/json":
		w.WriteHeader(d.list)
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/json"):
		w.WriteHeader(d.inspect)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (d *dockerAPI) set(inspect, restart int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.inspect, d.restart = inspect, restart
}

func (d *dockerAPI) requests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.seen...)
}

func withDocker(t *testing.T, more ...string) (*inside, *dockerAPI) {
	t.Helper()
	d := &dockerAPI{inspect: 200, restart: 204, list: 403}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	env := append([]string{"RESTART_METHOD=proxy", "TRAEFIK_CONTAINER=edge", "TMA_RESTART_LIMIT=off", "TMA_RESTART_TOTAL_LIMIT=off"}, more...)
	return within(t, t.TempDir(), append(env, "DOCKER_HOST=tcp://"+srv.Listener.Addr().String())...), d
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

func TestTheRestartFollowsTheAnswer(t *testing.T) {
	a, d := withDocker(t)
	begin := time.Now()
	if w := a.ask("POST", "/api/static/restart", "", mainKey); w.Code != 200 || time.Since(begin) > restartWait {
		t.Fatalf("%d after %v: %s", w.Code, time.Since(begin), w.Body)
	}
	if got := d.requests(); len(got) != 1 || got[0] != "GET /containers/edge/json" {
		t.Fatalf("before the answer: %v", got)
	}
	eventually(t, "the restart", func() bool { return len(d.requests()) == 2 })
	if got := d.requests()[1]; got != "POST /containers/edge/restart?t=10" {
		t.Fatal(got)
	}
	if !d.agents[version.AgentUserAgent()] || len(d.agents) != 1 {
		t.Errorf("user agents %v", d.agents)
	}
}

func TestAFailedRestartStaysInTheStatusUntilTheNextOne(t *testing.T) {
	a, d := withDocker(t)
	d.set(200, 500)
	last := func() string { return a.restart.(*restart).lastError() }
	a.ask("POST", "/api/static/restart", "", mainKey)
	eventually(t, "the error", func() bool { return last() == "docker API returned 500 Internal Server Error" })
	if items, _ := a.events.since(0); len(items) != 1 || items[0].Kind != "restart" {
		t.Errorf("%+v", items)
	}
	if w := a.ask("GET", "/api/static/status", "", mainKey); !strings.Contains(w.Body.String(), `"restart_error":"docker API returned 500`) {
		t.Error(w.Body)
	}
	d.set(404, 204)
	a.ask("POST", "/api/static/restart", "", mainKey)
	if last() == "" {
		t.Error("a refused restart cleared the last error")
	}
	d.set(200, 204)
	a.ask("POST", "/api/static/restart", "", mainKey)
	if last() != "" {
		t.Error("the old error is still there")
	}
}

func TestStopWaitsForTheRestart(t *testing.T) {
	a, d := withDocker(t)
	a.ask("POST", "/api/static/restart", "", mainKey)
	a.stop(&http.Server{}, 5*time.Second)
	if len(d.requests()) != 2 {
		t.Fatalf("stopped with %v", d.requests())
	}
}

func TestMethodsNeverUseTheHostDefaults(t *testing.T) {
	for _, method := range []string{"", "magic"} {
		a, d := withDocker(t, "RESTART_METHOD="+method)
		a.cfg.RestartMethod = method
		if w := a.ask("POST", "/api/static/restart", "", mainKey); w.Code != 400 || codeOf(w) != "restart_method_missing" || a.restart.configured() || a.restart.afterCertChange(nil) {
			t.Errorf("%q: %d %s", method, w.Code, w.Body)
		}
		a.restart.started()
		if len(d.requests()) != 0 {
			t.Errorf("%q asked Docker: %v", method, d.requests())
		}
	}
	a := within(t, t.TempDir(), "RESTART_METHOD=poison-pill")
	if w := a.ask("POST", "/api/static/restart", "", mainKey); codeOf(w) != "signal_file_missing" || a.restart.afterCertChange(nil) {
		t.Errorf("%s", w.Body)
	}
}

func TestSSHAndBadHostsAreClearErrors(t *testing.T) {
	for host, want := range map[string]string{"ssh://root@docker": "ssh:// is not supported", "fd://x": "unknown scheme", "tcp://h:1?x": "not a valid address"} {
		a := within(t, t.TempDir(), "RESTART_METHOD=proxy", "DOCKER_HOST="+host)
		if w := a.ask("POST", "/api/static/restart", "", mainKey); w.Code != 500 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", host, w.Code, w.Body)
		}
		a.restart.started()
		if !strings.Contains(a.out.String(), want) {
			t.Errorf("%s: the start log says %q", host, a.out)
		}
	}
}

func TestTLSVariablesReachTheDockerClient(t *testing.T) {
	a := within(t, t.TempDir(), "RESTART_METHOD=proxy", "DOCKER_HOST=tcp://127.0.0.1:1", "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent-certs")
	if w := a.ask("POST", "/api/static/restart", "", mainKey); !strings.Contains(w.Body.String(), "/nonexistent-certs/ca.pem") {
		t.Errorf("%s", w.Body)
	}
	a = within(t, t.TempDir(), "RESTART_METHOD=proxy", "DOCKER_HOST=tcp://127.0.0.1:1", "DOCKER_TLS_VERIFY=1", "HOME=/nonexistent-home")
	if w := a.ask("POST", "/api/static/restart", "", mainKey); !strings.Contains(w.Body.String(), "/nonexistent-home/.docker/ca.pem") {
		t.Errorf("%s", w.Body)
	}
}

func TestDockerOverTCPUsesTheProxyVariablesOfTheAgent(t *testing.T) {
	d := &dockerAPI{inspect: 200, restart: 204, list: 403}
	proxy := httptest.NewServer(d)
	defer proxy.Close()
	for _, c := range []struct {
		env  []string
		want bool
	}{{[]string{"HTTP_PROXY=" + proxy.URL}, true}, {[]string{"HTTP_PROXY=" + proxy.URL, "NO_PROXY=docker.invalid"}, false}, {nil, false}} {
		a := within(t, t.TempDir(), append(c.env, "RESTART_METHOD=proxy", "TRAEFIK_CONTAINER=edge", "DOCKER_HOST=tcp://docker.invalid:2375")...)
		before := len(d.requests())
		w := a.ask("POST", "/api/static/restart", "", mainKey)
		if got := len(d.requests()) > before; got != c.want || (w.Code == 200) != c.want {
			t.Errorf("%v: through the proxy %v, %d %s", c.env, got, w.Code, w.Body)
		}
	}
	if got := d.requests()[0]; got != "GET http://docker.invalid:2375/containers/edge/json" {
		t.Error(got)
	}
}

func TestTheProxyCheckRunsOnceInFiveMinutes(t *testing.T) {
	a, d := withDocker(t)
	d.list = 200
	a.restart.started()
	eventually(t, "the warning", func() bool { return strings.Contains(a.out.String(), "allows more than restarting Traefik") })
	for range 3 {
		if w := a.ask("GET", "/api/static/status", "", mainKey); !strings.Contains(w.Body.String(), `"proxy_too_open":true`) {
			t.Error(w.Body)
		}
	}
	if got := strings.Join(d.requests(), " "); got != "GET /containers/json?limit=1" {
		t.Errorf("asked %s", got)
	}
	r := a.restart.(*restart)
	r.proxyAt = r.proxyAt.Add(-proxyKept)
	d.mu.Lock()
	d.list = 403
	d.mu.Unlock()
	if w := a.ask("GET", "/api/static/status", "", mainKey); !strings.Contains(w.Body.String(), `"proxy_too_open":false`) {
		t.Error(w.Body)
	}
}

func TestASignalPipeWithoutAReaderDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	a := within(t, dir, "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+pipe)
	begin := time.Now()
	if w := a.ask("POST", "/api/static/restart", "", mainKey); codeOf(w) != "signal_file_write_failed" || time.Since(begin) > 5*time.Second {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a.restart.afterCertChange(nil) || !strings.Contains(a.out.String(), "after a certificate change failed") {
		t.Errorf("a failed signal after a certificate change is not reported: %s", a.out)
	}
}

func TestASignalLinkIsNotFollowed(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"kept": "kept"})
	link := filepath.Join(dir, "restart.sig")
	os.Symlink(filepath.Join(dir, "kept"), link)
	a := within(t, dir, "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+link)
	if w := a.ask("POST", "/api/static/restart", "", mainKey); codeOf(w) != "signal_file_write_failed" || !strings.Contains(w.Body.String(), "it is a link") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if a.restart.afterCertChange(nil) || text(t, dir, "kept") != "kept" {
		t.Errorf("the file behind the link holds %q", text(t, dir, "kept"))
	}
}

func TestRestartLimits(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newRestartLimits(2, 3, func() time.Time { return now })
	take := func(caller string) (func(), time.Duration) {
		t.Helper()
		back, wait := l.take(caller)
		now = now.Add(time.Second)
		return back, wait
	}
	if _, wait := take("a"); wait != 0 {
		t.Fatal(wait)
	}
	back, _ := take("a")
	if _, wait := take("a"); wait != 58*time.Second {
		t.Errorf("third restart waits %v", wait)
	}
	if _, wait := take("b"); wait != 0 {
		t.Errorf("another caller waits %v", wait)
	}
	if _, wait := take("c"); wait != 56*time.Second {
		t.Errorf("over the total: %v", wait)
	}
	back()
	back()
	if len(l.all) != 2 || len(l.callers["a"]) != 1 {
		t.Errorf("after giving back: %d %d", len(l.all), len(l.callers["a"]))
	}
	if _, wait := take("c"); wait != 0 {
		t.Errorf("a slot given back is not free: %v", wait)
	}
	now = now.Add(restartWindow)
	late, _ := take("d")
	now = now.Add(restartWindow)
	take("d")
	late()
	if len(l.callers["d"]) != 1 || len(l.all) != 1 {
		t.Error("giving back an old slot frees a new one")
	}
	off := newRestartLimits(0, 0, time.Now)
	for range 50 {
		if _, wait := off.take("a"); wait != 0 {
			t.Fatal("no limit still waits")
		}
	}
	if len(off.callers) != 0 || len(off.all) != 0 {
		t.Error("no limit still counts")
	}
}

func TestARestartIsForgottenAfterOneMinute(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newRestartLimits(1, 1, func() time.Time { return now })
	l.take("a")
	now = now.Add(restartWindow - time.Second)
	if _, wait := l.take("a"); wait != time.Second {
		t.Errorf("just before: %v", wait)
	}
	now = now.Add(time.Second)
	if _, wait := l.take("a"); wait != 0 || len(l.all) != 1 || len(l.callers["a"]) != 1 {
		t.Errorf("after a minute: %v, %d and %d kept", wait, len(l.all), len(l.callers["a"]))
	}
}

func TestManyCallersDoNotResetTheTotal(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newRestartLimits(1, maxCallers+5, func() time.Time { return now })
	for i := range maxCallers + 5 {
		if _, wait := l.take(string(rune('a'+i%26)) + time.Duration(i).String()); wait != 0 {
			t.Fatal(i, wait)
		}
	}
	if len(l.callers) > maxCallers {
		t.Errorf("%d callers kept", len(l.callers))
	}
	if _, wait := l.take("new"); wait == 0 {
		t.Error("the total was forgotten")
	}
}

func TestSimultaneousRestartsStayWithinTheLimit(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir, "RESTART_METHOD=poison-pill", "SIGNAL_FILE_PATH="+filepath.Join(dir, "s"), "TMA_RESTART_LIMIT=3")
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range 20 {
		wg.Go(func() {
			w := a.ask("POST", "/api/static/restart", "", mainKey)
			mu.Lock()
			codes[w.Code]++
			mu.Unlock()
		})
	}
	wg.Wait()
	if codes[200] != 3 || codes[429] != 17 {
		t.Errorf("%v", codes)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "s")); string(b) != "restart" {
		t.Errorf("%q", b)
	}
}

func TestStatusUpNeedsAnAnswerOfTraefikInThreeSeconds(t *testing.T) {
	hang := make(chan struct{})
	answers := map[string]func(http.ResponseWriter){"ok": func(w http.ResponseWriter) { w.Write([]byte("{}")) }, "page": func(w http.ResponseWriter) { w.Write([]byte("<html>")) }, "hang": func(http.ResponseWriter) { <-hang }}
	kind := "ok"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answers[kind](w) }))
	defer srv.Close()
	defer close(hang)
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+srv.URL)
	for _, c := range []struct {
		kind string
		want bool
	}{{"ok", true}, {"page", false}, {"hang", false}} {
		kind = c.kind
		begin := time.Now()
		w := a.ask("GET", "/api/static/status", "", mainKey)
		if strings.Contains(w.Body.String(), `"up":true`) != c.want || time.Since(begin) > 6*time.Second {
			t.Errorf("%s: %s after %v", c.kind, w.Body, time.Since(begin))
		}
	}
	if a.traefik.(*traefik).limit != traefikTime {
		t.Error("the short limit is used for every request now")
	}
}

func TestAnInstallThatSetsTheTLSVariablesStillRestartsTraefik(t *testing.T) {
	for _, vars := range [][]string{{"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/certs"}, {"DOCKER_CERT_PATH=/certs"}, {"DOCKER_TLS_VERIFY=1"}, {"DOCKER_TLS_VERIFY=0"}} {
		for _, which := range []string{"v1", "v2", "v2"} {
			d := &dockerAPI{inspect: 200, restart: 204, list: 403}
			srv := httptest.NewServer(d)
			dir := t.TempDir()
			r := start(t, which, dir, append(vars, "RESTART_METHOD=proxy", "TRAEFIK_CONTAINER=edge", "DOCKER_HOST=tcp://"+strings.TrimPrefix(srv.URL, "http://"))...)
			if a := r.main("POST", "/api/static/restart", ""); a.status != 200 {
				t.Errorf("%s %v: %d %s", which, vars, a.status, a.body)
			}
			for range 100 {
				if strings.Contains(strings.Join(d.requests(), "\n"), "POST /containers/edge/restart?t=10") {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			r.stop()
			srv.Close()
			if got := strings.Join(d.requests(), "\n"); strings.Count(got, "POST /containers/edge/restart?t=10") != 1 {
				t.Errorf("%s %v asked\n%s", which, vars, got)
			}
			if told := strings.Count(r.out.String(), "answers without TLS"); which == "v2" && told != 1 {
				t.Errorf("%v: told %d times\n%s", vars, told, r.out)
			}
		}
	}
}

func TestAnHTTPSAddressTrustedByTheSystemStillWorks(t *testing.T) {
	d := &dockerAPI{inspect: 200, restart: 204, list: 403}
	srv := httptest.NewTLSServer(d)
	defer srv.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "system.crt")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	for _, vars := range [][]string{nil, {"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent"}, {"DOCKER_CERT_PATH=/nonexistent"}} {
		for _, which := range []string{"v1", "v2"} {
			r := start(t, which, t.TempDir(), append(vars, "SSL_CERT_FILE="+ca, "RESTART_METHOD=proxy", "TRAEFIK_CONTAINER=edge", "DOCKER_HOST="+srv.URL)...)
			if a := r.main("POST", "/api/static/restart", ""); a.status != 200 {
				t.Errorf("%s %v: %d %s", which, vars, a.status, a.body)
			}
			r.stop()
		}
	}
}
