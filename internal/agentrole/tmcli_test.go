package agentrole

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const tmCLICases = "../../contract/upgrade/agent/tmcli"

var (
	unitLine    = regexp.MustCompile(`(?m)^Environment="([^"]*)"$`)
	composeLine = regexp.MustCompile(`(?m)^      - ([A-Z_]+=.*)$`)
	secretLine  = regexp.MustCompile(`(?m)^([A-Z_]+)='(.*)'$`)
)

func casesOfTheCLI(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	folders, _ := filepath.Glob(filepath.Join(tmCLICases, "ag*"))
	for _, f := range folders {
		env := secretLine.FindAllStringSubmatch(gitText(t, filepath.Join(f, "env")), -1)
		replace := []string{}
		var list []string
		for _, m := range env {
			replace = append(replace, "${"+m[1]+"}", m[2])
			if text := gitText(t, filepath.Join(f, "tma.service")); text != absent {
				list = append(list, m[1]+"="+m[2])
			}
		}
		text, find := gitText(t, filepath.Join(f, "tma.service")), unitLine
		if text == absent {
			text, find = gitText(t, filepath.Join(f, "docker-compose.yml")), composeLine
			if at := strings.Index(text, "  traefik-manager-agent:\n"); at >= 0 {
				text = text[at:]
				if end := strings.Index(text, "    volumes:"); end > 0 {
					text = text[:end]
				}
			}
		}
		for _, m := range find.FindAllStringSubmatch(text, -1) {
			list = append(list, strings.NewReplacer(replace...).Replace(m[1]))
		}
		out[filepath.Base(f)] = list
	}
	return out
}

func inFolder(t *testing.T, dir, port string, env []string) (out []string, key, listens string) {
	t.Helper()
	listens = "8090"
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case "TMA_API_KEY":
			key = value
		case "TMA_PORT":
			listens, value = value, port
		case "TRAEFIK_API_URL", "CROWDSEC_LAPI_URL":
			value = "http://127.0.0.1:1"
		case "DOCKER_HOST":
			value = "tcp://127.0.0.1:1"
		case "CONFIG_PATH", "STATIC_CONFIG_PATH", "ACME_JSON_PATH", "ACCESS_LOG_PATH", "PLUGINS_DIR", "SIGNAL_FILE_PATH":
			value = filepath.Join(dir, value)
			switch {
			case name == "CONFIG_PATH" && filepath.Ext(value) == "":
				writeTo(t, filepath.Join(value, "dynamic.yml"), "http: {}\n")
			case name == "PLUGINS_DIR":
				os.MkdirAll(value, 0o755)
			case name == "SIGNAL_FILE_PATH":
				os.MkdirAll(filepath.Dir(value), 0o755)
			case name == "ACME_JSON_PATH":
				writeTo(t, value, "{}")
			default:
				writeTo(t, value, "# file\n")
			}
		}
		out = append(out, name+"="+value)
	}
	if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "TMA_PORT=") }) {
		out = append(out, "TMA_PORT="+port)
	}
	return append(out, "BACKUP_DIR="+filepath.Join(dir, "backups"), "PATH="+os.Getenv("PATH"), "HOME="+dir, "GIT_CONFIG_GLOBAL=/dev/null"), key, listens
}

func TestEveryAgentOfTheTMCLIStarts(t *testing.T) {
	cases := casesOfTheCLI(t)
	if len(cases) != 18 {
		t.Fatalf("%d cases", len(cases))
	}
	ports := map[string]bool{}
	for name, env := range cases {
		if len(env) < 4 {
			t.Fatalf("%s: %v", name, env)
		}
		answers := map[string]map[string]string{}
		for _, which := range []string{"v1", "v2"} {
			dir, port := t.TempDir(), freePort(t)
			vars, key, listens := inFolder(t, dir, port, env)
			ports[listens] = true
			var out bytes.Buffer
			cmd := exec.Command(program(t, which))
			cmd.Env, cmd.Stderr = vars, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			base := "http://127.0.0.1:" + port
			up := false
			for range 200 {
				if resp, err := http.Get(base + "/health"); err == nil {
					resp.Body.Close()
					up = resp.StatusCode == 200
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			r := &running{t: t, url: base, dir: dir}
			answers[which] = map[string]string{}
			if up {
				for _, path := range []string{"/health", "/api/configs", "/api/static/status", "/api/backups", "/api/backup/git/status", "/api/traefik/certs/status", "/api/traefik/logs", "/api/static", "/api/keys"} {
					a := r.ask("GET", path, "", "X-Api-Key", key)
					answers[which][path] = http.StatusText(a.status) + " " + steady(r, a.body)
				}
				if a := r.ask("GET", "/api/configs", ""); a.status != 401 {
					t.Errorf("%s %s: %d without a key", name, which, a.status)
				}
			}
			cmd.Process.Signal(syscall.SIGTERM)
			err := cmd.Wait()
			if !up || which == "v2" && err != nil {
				t.Errorf("%s %s: up %v, %v\n%s", name, which, up, err, &out)
			}
			for _, kv := range vars {
				if secret, v, _ := strings.Cut(kv, "="); (strings.HasSuffix(secret, "_KEY") || strings.HasSuffix(secret, "_TOKEN") || strings.HasSuffix(secret, "_PASSWORD")) && strings.Contains(out.String(), v) {
					t.Errorf("%s %s: %s is in the log", name, which, secret)
				}
			}
		}
		for path, old := range answers["v1"] {
			if now := answers["v2"][path]; now != old {
				t.Errorf("%s %s:\nv1 %s\nv2 %s", name, path, old, now)
			}
		}
	}
	if !ports["8090"] || !ports["8095"] {
		t.Errorf("ports %v", ports)
	}
}
