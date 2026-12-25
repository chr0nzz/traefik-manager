package agentrole

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

func loaded(t *testing.T, environ ...string) *Config {
	t.Helper()
	c, err := Load(append([]string{"TMA_API_KEY=k"}, environ...))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDefaultsAreTheAgentsOwn(t *testing.T) {
	c := loaded(t)
	got := *c
	want := Config{APIKey: "k", Port: "8090", RateLimit: 300, MaxBodyBytes: 10 << 20, RestartLimit: 3, RestartTotalLimit: 10,
		TraefikContainer: "traefik", TraefikAPIURL: "http://traefik:8080", ConfigPath: "/app/config", BackupDir: "/app/backups",
		CrowdSecReadTimeout: 20, CrowdSecAlertLimit: 500, GitBackupBranch: "main", GitBackupAutoPush: true,
		GitBackupCommitMsg: "traefik-manager: {action} at {timestamp}"}
	if !equalConfig(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	empty := loaded(t, "TMA_PORT=", "CONFIG_PATH=", "BACKUP_DIR=", "TRAEFIK_API_URL=", "TRAEFIK_CONTAINER=", "GIT_BACKUP_BRANCH=",
		"GIT_BACKUP_COMMIT_MESSAGE=", "TMA_RATE_LIMIT=", "RESTART_METHOD=", "SIGNAL_FILE_PATH=", "CROWDSEC_READ_TIMEOUT=", "GIT_BACKUP_AUTO_PUSH=")
	got = *empty
	if !equalConfig(got, want) {
		t.Fatalf("an empty value must mean the default\ngot  %+v\nwant %+v", got, want)
	}
}

func equalConfig(a, b Config) bool { return string(dump(a)) == string(dump(b)) }

func TestHostDefaultsNeverReachSharedCode(t *testing.T) {
	c := loaded(t)
	control := &traefikctl.Control{Lookup: c.Lookup}
	if control.Method() != "" || control.CanRestart() || control.SignalFile() != "" {
		t.Fatalf("host defaults leaked in: method %q signal file %q", control.Method(), control.SignalFile())
	}
	if host := (&traefikctl.Control{Lookup: func(string) (string, bool) { return "", false }}); host.Method() != "proxy" || host.SignalFile() == "" {
		t.Fatal("the host has no other defaults any more, this test proves nothing")
	}
	c = loaded(t, "RESTART_METHOD= Socket ", "TRAEFIK_CONTAINER=edge", "SIGNAL_FILE_PATH=/s", "DOCKER_HOST=tcp://p:2375", "RESTART_LIMIT=1 per day", "SETTINGS_PATH=/x")
	control = &traefikctl.Control{Lookup: c.Lookup}
	if control.Method() != "socket" || control.Container() != "edge" || control.SignalFile() != "/s" || c.Getenv("DOCKER_HOST") != "tcp://p:2375" {
		t.Fatal("the agent's own values do not reach shared code")
	}
	for _, name := range []string{"RESTART_LIMIT", "SETTINGS_PATH", "TMA_API_KEY"} {
		if v, ok := c.Lookup(name); ok {
			t.Errorf("%s=%q is offered to shared code", name, v)
		}
	}
}

func TestValuesAreReadOnceAndSecretsStayOutOfChildren(t *testing.T) {
	c := loaded(t, "PATH=/bin", "HTTPS_PROXY=http://p:1", "PATH=/other", "TRAEFIK_API_PASSWORD=s1", "CROWDSEC_API_KEY=s2",
		"CROWDSEC_MACHINE_PASSWORD=s3", "GIT_BACKUP_TOKEN=s4", "broken")
	if got := strings.Join(c.Environ(), "|"); got != "PATH=/bin|HTTPS_PROXY=http://p:1" {
		t.Fatalf("child environment %q", got)
	}
	if c.Getenv("HTTPS_PROXY") != "http://p:1" || c.GitBackupToken != "s4" {
		t.Fatal("values lost")
	}
	c.Environ()[0] = "changed"
	if c.Environ()[0] != "PATH=/bin" {
		t.Fatal("a caller can change the stored environment")
	}
}

func TestAKeyIsRequired(t *testing.T) {
	for _, environ := range [][]string{nil, {"TMA_API_KEY="}, {"TMA_API_KEY= \t\n"}} {
		if _, err := Load(environ); err != errNoKey {
			t.Errorf("%q: %v", environ, err)
		}
	}
	c, err := Load([]string{"TMA_API_KEY= key\n"})
	if err != nil || c.APIKey != "key" {
		t.Fatalf("%v %v", c, err)
	}
}

func TestOnlyTheAgentRole(t *testing.T) {
	for _, role := range []string{"", "agent", " Agent "} {
		if _, err := Load([]string{"TMA_API_KEY=k", "TM_ROLE=" + role}); err != nil {
			t.Errorf("%q: %v", role, err)
		}
	}
	for _, role := range []string{"host", "HOST", "both"} {
		if _, err := Load([]string{"TM_ROLE=" + role}); err == nil || !strings.Contains(err.Error(), "only runs as an agent") {
			t.Errorf("%q: %v", role, err)
		}
	}
}

func TestRestartMethodIsCaseInsensitive(t *testing.T) {
	for _, v := range []string{"Proxy", "PROXY", " proxy "} {
		if got := loaded(t, "RESTART_METHOD="+v).RestartMethod; got != "proxy" {
			t.Errorf("%q: %q", v, got)
		}
	}
}

func TestRestartLimitWords(t *testing.T) {
	for _, word := range []string{"off", "OFF", "false", "none", " off ", "0"} {
		if c := loaded(t, "TMA_RESTART_LIMIT="+word, "TMA_RESTART_TOTAL_LIMIT="+word); c.RestartLimit != 0 || c.RestartTotalLimit != 0 {
			t.Errorf("%q: %d and %d", word, c.RestartLimit, c.RestartTotalLimit)
		}
	}
	if c := loaded(t, "TMA_RESTART_LIMIT=5", "TMA_RESTART_TOTAL_LIMIT=junk"); c.RestartLimit != 5 || c.RestartTotalLimit != 10 {
		t.Errorf("%d and %d", c.RestartLimit, c.RestartTotalLimit)
	}
}

func TestBodyLimitRange(t *testing.T) {
	for v, want := range map[string]int64{"": 10, "50": 50, " 7 ": 7, "0": 1, "-3": 1, "4096": 1024, "x": 10} {
		if got := loaded(t, "TMA_MAX_BODY_MB="+v).MaxBodyBytes; got != want<<20 {
			t.Errorf("%q: %d", v, got)
		}
	}
}

const configProbe = `package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestDumpConfig(t *testing.T) { json.NewEncoder(os.Stdout).Encode(loadConfig()) }
`

func fields(t *testing.T, data []byte) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	return out
}

func dump(c Config) []byte {
	b, _ := json.Marshal(c)
	return b
}

func TestConfigMatchesTheV1Agent(t *testing.T) {
	values := []string{"", "0", "1", "5", " 5 ", "-1", "abc", "true", "TRUE", " true", "yes", "no", "False", "off", "None", "99999999", "1.5", "99999999999999999999", "/some/path", " Proxy "}
	names := []string{"TMA_API_KEY", "TMA_PORT", "TMA_RATE_LIMIT", "TMA_MAX_BODY_MB", "TMA_RESTART_LIMIT", "TMA_RESTART_TOTAL_LIMIT", "TMA_DEBUG",
		"TRAEFIK_API_URL", "TRAEFIK_API_USER", "TRAEFIK_API_PASSWORD", "TRAEFIK_INSECURE_SKIP_VERIFY", "CONFIG_PATH", "STATIC_CONFIG_PATH",
		"ACME_JSON_PATH", "ACCESS_LOG_PATH", "PLUGINS_DIR", "RESTART_METHOD", "TRAEFIK_CONTAINER", "DOCKER_HOST", "SIGNAL_FILE_PATH", "BACKUP_DIR",
		"BACKUP_KEEP_COUNT", "CROWDSEC_LAPI_URL", "CROWDSEC_API_KEY", "CROWDSEC_MACHINE_ID", "CROWDSEC_MACHINE_PASSWORD", "CROWDSEC_CLIENT_CERT",
		"CROWDSEC_CLIENT_KEY", "CROWDSEC_CA_CERT", "CROWDSEC_READ_TIMEOUT", "CROWDSEC_ALERT_LIMIT", "GIT_BACKUP_ENABLED", "GIT_BACKUP_AUTO_PUSH",
		"GIT_BACKUP_REPO", "GIT_BACKUP_BRANCH", "GIT_BACKUP_USERNAME", "GIT_BACKUP_TOKEN", "GIT_BACKUP_COMMIT_MESSAGE"}
	overlay := t.TempDir()
	probe := filepath.Join(overlay, "probe.go")
	os.WriteFile(probe, []byte(configProbe), 0o600)
	agent, err := filepath.Abs(filepath.Join("..", "..", "contract", "agent-v1"))
	if err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(overlay, "overlay.json")
	os.WriteFile(spec, []byte(`{"Replace":{"`+filepath.Join(agent, "zz_probe_test.go")+`":"`+probe+`"}}`), 0o600)
	bin := filepath.Join(overlay, "v1.test")
	build := exec.Command("go", "test", "-overlay", spec, "-c", "-o", bin, ".")
	build.Dir = agent
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	compared := 0
	for _, value := range append(values, "\x00unset") {
		environ := []string{}
		if value != "\x00unset" {
			for _, n := range names {
				environ = append(environ, n+"="+value)
			}
		}
		cmd := exec.Command(bin, "-test.run", "^TestDumpConfig$")
		cmd.Env = environ
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		line, _, _ := bytes.Cut(out, []byte("\n"))
		old := fields(t, line)
		c, err := Load(slices.Concat([]string{"TMA_API_KEY=k"}, environ))
		if value != "\x00unset" {
			c, err = Load(environ)
		}
		if strings.TrimSpace(value) == "" || value == "\x00unset" {
			if value != "\x00unset" && err != errNoKey {
				t.Fatalf("%q: %v", value, err)
			}
			c = loaded(t, dropKey(environ)...)
			c.APIKey = ""
		} else if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		now := fields(t, dump(*c))
		for name, want := range old {
			if name == "PluginsDir" {
				continue
			}
			compared++
			if now[name] != want {
				t.Errorf("%q %s: %q, v1 %q", value, name, now[name], want)
			}
		}
	}
	if compared < 700 {
		t.Fatalf("only %d values compared", compared)
	}
}

func dropKey(environ []string) []string {
	return slices.DeleteFunc(slices.Clone(environ), func(kv string) bool { return strings.HasPrefix(kv, "TMA_API_KEY=") })
}
