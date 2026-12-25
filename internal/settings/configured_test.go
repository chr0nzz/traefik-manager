package settings

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func testPaths(t *testing.T, env map[string]string) (*Paths, string) {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "config"), 0o755)
	env["BACKUP_DIR"] = filepath.Join(dir, "backups")
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	return &Paths{Store: &Store{Path: filepath.Join(dir, "config", "manager.yml"), Env: lookup}, AppDir: filepath.Join(dir, "app")}, dir
}

func saved(key string, v any) yamlrt.Map { return yamlrt.Map{{Key: key, Value: v}} }

func TestConfiguredPath(t *testing.T) {
	env := map[string]string{}
	p, dir := testPaths(t, env)
	static := filepath.Join(dir, "traefik.yml")
	os.WriteFile(static, nil, 0o600)
	var logs bytes.Buffer
	warn := log.New(&logs, "", 0)
	if got, spec, ok := p.Configured("static", saved("static_config_path", "  "+static+" "), warn); !ok || spec != nil || got != static {
		t.Fatalf("spaces: %q %v %v", got, spec, ok)
	}
	if got, spec, ok := p.Configured("static", saved("static_config_path", int64(5)), log.New(io.Discard, "", 0)); !ok || spec == nil || got != "" {
		t.Fatalf("a number: %q %v %v", got, spec, ok)
	}
	own := filepath.Join(dir, "config", "agents.yml")
	for range 3 {
		if got, spec, ok := p.Configured("static", saved("static_config_path", own), warn); !ok || spec == nil || got != "" {
			t.Fatalf("own file: %q %v %v", got, spec, ok)
		}
	}
	if strings.Count(logs.String(), "Ignoring static_config_path from manager.yml: "+own) != 1 {
		t.Fatalf("logs %q", logs.String())
	}
	if got, _, _ := p.Configured("acme", nil, warn); got != "/app/acme.json" {
		t.Fatalf("default %q", got)
	}
	env["ACME_JSON_PATH"] = ""
	if got, _, _ := p.Configured("acme", nil, warn); got != "" {
		t.Fatalf("empty variable %q", got)
	}
	if got, _, ok := p.Configured("static", nil, warn); !ok || got != "" {
		t.Fatalf("unset %q %v", got, ok)
	}
	env["STATIC_CONFIG_PATH"] = "/x.yml"
	if got, _, ok := p.Configured("static", nil, warn); !ok || got != "/x.yml" {
		t.Fatalf("set %q %v", got, ok)
	}
}

func TestReaderRefusesOtherFiles(t *testing.T) {
	env := map[string]string{}
	p, dir := testPaths(t, env)
	mk := func(rel string) string {
		full := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, nil, 0o600)
		return full
	}
	store, stores := mk("le/acme.json"), mk("stores/a.json")
	next, secret, envLog, dyn := mk("le/other.json"), mk("secret/key.json"), mk("logs/access.log"), mk("dyn/a.yml")
	link := filepath.Join(dir, "stores", "link.json")
	os.Symlink(secret, link)
	env["ACCESS_LOG_PATH"] = envLog
	r := p.Reader([]string{filepath.Join(dir, "dyn", "x.yml")}, store+", "+filepath.Dir(stores))
	for _, ok := range []string{store, stores, envLog, dyn, filepath.Join(dir, "backups", "a.bak"), filepath.Join(dir, "config", "x.json")} {
		if r.Resolve(ok, nil) != ok {
			t.Errorf("%s refused", ok)
		}
	}
	var logs bytes.Buffer
	warn := log.New(&logs, "", 0)
	for _, bad := range []string{next, secret, link, filepath.Join(dir, "stores", "..", "secret", "key.json"), filepath.Join(dir, "storesX"), "/etc/passwd", ""} {
		if got := r.Resolve(bad, warn); got != "" {
			t.Errorf("%s read as %s", bad, got)
		}
	}
	if strings.Count(logs.String(), "Blocked read of unsafe path: '") != 6 {
		t.Errorf("logs %q", logs.String())
	}
	env["ACME_JSON_PATH"] = "/acme.json"
	if p.Reader(nil).Resolve("/etc/shadow", nil) != "" {
		t.Error("a store in / opened every file")
	}
	if p.Reader(nil).Resolve("/acme.json", nil) != "/acme.json" {
		t.Error("a store in / is refused")
	}
}
