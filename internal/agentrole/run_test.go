package agentrole

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

func fails(t *testing.T, which string, environ ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program(t, which))
	cmd.Env = append([]string{}, environ...)
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

var stamp = regexp.MustCompile(`(?m)^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)

func TestFailedStartsMatchTheV1Agent(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	taken := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	dir := t.TempDir()
	rest := []string{"CONFIG_PATH=" + dir, "BACKUP_DIR=" + dir, "TMA_API_KEY=k"}
	for name, environ := range map[string][]string{"no key": {}, "empty key": {"TMA_API_KEY= "}, "port taken": append(rest, "TMA_PORT="+taken), "bad port": append(rest, "TMA_PORT=99999")} {
		oldCode, oldText := fails(t, "v1", environ...)
		code, text := fails(t, "v2", environ...)
		tail := func(s string) string {
			lines := strings.Split(strings.TrimSpace(stamp.ReplaceAllString(s, "")), "\n")
			return lines[len(lines)-1]
		}
		if code != 1 || oldCode != 1 || tail(text) != tail(oldText) || !stamp.MatchString(text) {
			t.Errorf("%s: %d %q, v1 %d %q", name, code, text, oldCode, oldText)
		}
	}
	if code, text := fails(t, "v2", "TMA_API_KEY=k", "TM_ROLE=host"); code != 1 || !strings.Contains(text, `TM_ROLE="host"`) || !strings.Contains(text, "only runs as an agent") {
		t.Errorf("TM_ROLE=host: %d %q", code, text)
	}
}

func TestStartLineHidesCredentials(t *testing.T) {
	r := start(t, "v2", t.TempDir(), "TRAEFIK_API_USER=u", "TRAEFIK_API_PASSWORD=pw-secret", "GIT_BACKUP_TOKEN=git-secret", "CROWDSEC_API_KEY=cs-secret", "TMA_DEBUG=1")
	if !strings.Contains(r.out.String(), "TMA v"+version.App+" listening on :") || !strings.Contains(r.out.String(), "traefik-auth=true") {
		t.Fatal(r.out)
	}
	for _, secret := range []string{mainKey, "pw-secret", "git-secret", "cs-secret"} {
		if strings.Contains(r.out.String(), secret) {
			t.Errorf("%s in the log", secret)
		}
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, address := range []string{"http://admin:url-secret@traefik:8080", "admin:url-secret@traefik:8080", "url-secret@traefik:8080", "http:/admin:url-secret@traefik:8080", "http://admin:x/url-secret@traefik:8080",
		"http://url-secret:12/x@traefik:8080", "http://url-secret:80?x@traefik:8080", "http://us/url-secret:pw@traefik:8080"} {
		a := within(t, dir, "TMA_PORT="+freePort(t), "TRAEFIK_API_URL="+address)
		if code := a.Run(ctx); code != 0 || strings.Contains(a.out.String(), "url-secret") || !strings.Contains(a.out.String(), "***@traefik:8080") {
			t.Fatalf("%s: %d %s", address, code, a.out)
		}
	}
}

func TestACleanStopEndsWithZero(t *testing.T) {
	r := start(t, "v2", t.TempDir())
	r.main("GET", "/api/keys", "")
	begin := time.Now()
	r.stop()
	if r.code != 0 || time.Since(begin) > stopTime || !strings.Contains(r.out.String(), "Stopping") {
		t.Fatalf("code %d after %v: %s", r.code, time.Since(begin), r.out)
	}
}

func TestAStopFinishesRequestsAndTasks(t *testing.T) {
	a := within(t, t.TempDir())
	entered, release := make(chan struct{}), make(chan struct{})
	finished := false
	a.routes[0].serve = func(w http.ResponseWriter, c *call) {
		a.background(func(context.Context) { <-release; time.Sleep(50 * time.Millisecond); finished = true })
		close(entered)
		<-release
		reply(w, "done")
	}
	srv := a.server()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	got := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest("GET", "http://"+ln.Addr().String()+"/api/events", nil)
		req.Header.Set("X-Api-Key", mainKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			got <- 0
			return
		}
		resp.Body.Close()
		got <- resp.StatusCode
	}()
	<-entered
	go func() { time.Sleep(100 * time.Millisecond); close(release) }()
	a.stop(srv, 5*time.Second)
	if code := <-got; code != 200 || !finished {
		t.Fatalf("request %d, task finished %v", code, finished)
	}
}

func TestAStopDoesNotWaitForever(t *testing.T) {
	if stopTime >= 10*time.Second {
		t.Fatal("Docker ends the container after 10 s")
	}
	a := within(t, t.TempDir())
	stopped := make(chan struct{})
	a.background(func(ctx context.Context) { <-ctx.Done(); close(stopped) })
	begin := time.Now()
	a.stop(a.server(), 200*time.Millisecond)
	if took := time.Since(begin); took < 200*time.Millisecond || took > 3*time.Second || !strings.Contains(a.out.String(), "background task is still running") {
		t.Fatalf("%v %s", took, a.out)
	}
	a.cancel()
	<-stopped
}

const unit = `[Service]
Environment="TRAEFIK_API_URL=http://localhost:8080"
Environment="CONFIG_PATH=<D>/etc/dynamic.yml"
Environment="RESTART_METHOD=socket"
Environment="TRAEFIK_CONTAINER=traefik"
Environment="ACME_JSON_PATH=<D>/etc/acme.json"
Environment="ACCESS_LOG_PATH=<D>/log/access.log"
Environment="PLUGINS_DIR=<D>/etc/plugins"
Environment="TMA_PORT=<P>"
ExecStart=/usr/local/bin/tma
Restart=on-failure
`

const compose = `services:
  traefik-manager-agent:
    environment:
      - TMA_API_KEY=k
      - TRAEFIK_API_URL=http://traefik:8080
      - TMA_RATE_LIMIT=300
      - TMA_PORT=<P>
      - CONFIG_PATH=<D>/dynamic
      - RESTART_METHOD=proxy
      - TRAEFIK_CONTAINER=traefik
      - DOCKER_HOST=tcp://127.0.0.1:1
      - BACKUP_DIR=<D>/backups
      - CROWDSEC_LAPI_URL=http://crowdsec:8080
      - GIT_BACKUP_ENABLED=true
      - GIT_BACKUP_BRANCH=main
      - GIT_BACKUP_AUTO_PUSH=false
      - PUID=1000
`

func TestExistingUnitAndComposeFilesStart(t *testing.T) {
	line := regexp.MustCompile(`(?m)^(?:Environment="(.+)"|      - (.+))$`)
	for name, text := range map[string]string{"unit": unit, "compose": compose} {
		dir, port := t.TempDir(), freePort(t)
		os.MkdirAll(filepath.Join(dir, "etc"), 0o755)
		cmd := exec.Command(program(t, "v2"))
		cmd.Env = []string{"TMA_API_KEY=k", "BACKUP_DIR=" + dir}
		for _, m := range line.FindAllStringSubmatch(strings.NewReplacer("<D>", dir, "<P>", port).Replace(text), -1) {
			cmd.Env = append(cmd.Env, m[1]+m[2])
		}
		if len(cmd.Env) < 10 {
			t.Fatalf("%s: %v", name, cmd.Env)
		}
		out := &safeBuffer{}
		cmd.Stderr = out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		status := 0
		for range 200 {
			if resp, err := http.Get("http://127.0.0.1:" + port + "/health"); err == nil {
				resp.Body.Close()
				status = resp.StatusCode
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		cmd.Process.Kill()
		cmd.Wait()
		if status != 200 {
			t.Errorf("%s: %s", name, out)
		}
	}
}

func TestTheAgentCarriesNoHostCodeAndReadsNoEnvironment(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "../../cmd/tma").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"launcher", "gate", "authapi", "settingsapi", "notify", "monitor", "geoip", "routesapi"} {
		if strings.Contains(string(out), "traefik-manager/internal/"+p+"\n") {
			t.Errorf("tma links internal/%s", p)
		}
	}
	files, _ := filepath.Glob("*.go")
	reads := regexp.MustCompile(`os\.(Getenv|LookupEnv|Environ|ExpandEnv)|ProxyFromEnvironment|reach\.Default\(|NewHTTPClient\(nil\)`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := reads.Find(b); m != nil {
			t.Errorf("%s uses %s", f, m)
		}
	}
}

func TestAShortKeyIsNamedOnceAtTheStart(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for key, warnings := range map[string]int{"hunter2-short": 1, "nineteen-characters": 1, "twenty-characters-ok": 0} {
		a := within(t, t.TempDir(), "TMA_PORT="+freePort(t))
		a.cfg.APIKey = key
		if code := a.Run(ctx); code != 0 {
			t.Fatal(code)
		}
		out := a.out.String()
		if strings.Count(out, "TMA_API_KEY is short") != warnings || strings.Contains(out, key) || strings.Contains(out, fmt.Sprint(" ", len(key), " ")) {
			t.Errorf("%d characters: %s", len(key), out)
		}
	}
}
