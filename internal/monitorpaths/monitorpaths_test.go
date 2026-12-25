package monitorpaths

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

func put(t *testing.T, root, path string, b []byte) {
	t.Helper()
	p := filepath.Join(root, path)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func rig(t *testing.T, root string, env map[string]string) (*settings.Paths, *Rule) {
	t.Helper()
	all := map[string]string{"SETTINGS_PATH": filepath.Join(root, "config", "manager.yml"), "BACKUP_DIR": filepath.Join(root, "backups"),
		"CONFIG_PATHS": filepath.Join(root, "config", "dynamic.yml"), "STATIC_CONFIG_PATH": ""}
	for k, v := range env {
		all[k] = v
	}
	lookup := func(k string) (string, bool) { v, ok := all[k]; return v, ok }
	paths := &settings.Paths{Store: &settings.Store{Path: all["SETTINGS_PATH"], Env: lookup}, AppDir: filepath.Join(root, "app")}
	return paths, New(paths, lookup)
}

func TestPathsLikeV1(t *testing.T) {
	raw, _, err := decided.Load(filepath.Join("testdata", "paths.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Files, Links, Configs map[string]string
		Setups                map[string]map[string]any
		Cases                 [][4]string
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	root, _ := filepath.EvalSymlinks(t.TempDir())
	fill := func(s string) string { return strings.ReplaceAll(s, "<R>", root) }
	for path, content := range v.Files {
		put(t, root, path, latin1(content))
	}
	os.MkdirAll(filepath.Join(root, "links"), 0o755)
	for path, target := range v.Links {
		os.Symlink(target, filepath.Join(root, path))
	}
	setup, bad, refused := "", 0, 0
	var paths *settings.Paths
	var saved yamlrt.Map
	left := map[string]int{}
	for _, c := range v.Cases {
		if c[0] != setup {
			setup = c[0]
			s := v.Setups[setup]
			conf := func(k string) []byte {
				name, _ := s[k].(string)
				return []byte(fill(v.Configs[name]))
			}
			env := map[string]string{}
			if _, two := s["second"]; two {
				env["CONFIG_PATHS"] = fill("<R>/config/dynamic.yml,<R>/config/second.yml")
			}
			put(t, root, "config/dynamic.yml", conf("config"))
			put(t, root, "config/second.yml", conf("second"))
			put(t, root, "config/traefik.yml", conf("static"))
			put(t, root, "config/traefik.toml", []byte("[a]\n  key = \""+root+"/certs/a.bin\"\n"))
			more, _ := s["env"].(map[string]any)
			for k, x := range more {
				env[k] = fill(x.(string))
			}
			saved = yamlrt.Map{}
			for k, x := range s {
				if text, ok := x.(string); ok && k != "config" && k != "static" && k != "second" {
					saved = append(saved, yamlrt.Item{Key: k, Value: fill(text)})
				}
			}
			paths, _ = rig(t, root, env)
		}
		spec, ok := paths.Problem(c[1], fill(c[2]), saved)
		if !ok {
			left[setup]++
			continue
		}
		got := ""
		if spec != nil {
			got = strings.ReplaceAll(i18n.Render(spec, i18n.Null), root, "<R>")
			refused++
		}
		if got != c[3] {
			if bad++; bad < 40 {
				t.Errorf("%s %s %q: %q, v1 %q", c[0], c[1], c[2], got, c[3])
			}
		}
	}
	t.Logf("%d cases, %d refused, left to v1 %v", len(v.Cases), refused, left)
	if len(v.Cases) < 4000 || refused < 1500 {
		t.Error("too few cases")
	}
	for name := range left {
		t.Errorf("%s is left to v1", name)
	}
}

func TestGuardIsNeeded(t *testing.T) {
	root := t.TempDir()
	paths, _ := rig(t, root, nil)
	paths.Guard = nil
	for _, kind := range []string{"log", "geoip"} {
		if _, ok := paths.Problem(kind, "/x/access.log", nil); ok {
			t.Errorf("%s decided without the rule", kind)
		}
		field := map[string]string{"log": "access_log_path", "geoip": "geoip_db_path"}[kind]
		if _, _, ok := paths.Configured(kind, yamlrt.Map{{Key: field, Value: "/x/access.log"}}, nil); ok {
			t.Errorf("%s configured without the rule", kind)
		}
	}
	if _, ok := paths.Problem("acme", "/x/acme.json", nil); !ok {
		t.Error("acme needs no rule")
	}
}

func TestChangedFilesAreReadAgain(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	paths, _ := rig(t, root, nil)
	secret := filepath.Join(root, "certs", "a.bin")
	put(t, root, "certs/a.bin", []byte("x"))
	put(t, root, "config/dynamic.yml", []byte("http: {}\n"))
	check := func() bool { spec, ok := paths.Problem("log", secret, nil); return ok && spec != nil }
	if check() {
		t.Fatal("refused too early")
	}
	put(t, root, "config/dynamic.yml", []byte("tls:\n  certificates:\n    - keyFile: "+secret+"\n"))
	if !check() {
		t.Error("the config changed, the key is still a log")
	}
}

func TestASecretOfAContainerIsNoLog(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	paths, _ := rig(t, root, nil)
	os.Symlink("/run/secrets", filepath.Join(root, "linked"))
	for path, refused := range map[string]bool{"/run/secrets/cf_token": true, "/run/secrets/access_token": true, "/run/secrets/traefik/access.log": true, "/run/secrets": true,
		"/run/credentials/traefik.service/token": true, filepath.Join(root, "linked", "cf_token"): true, "/var/log/../../run/secrets/x": true,
		"/run/secretslog/access.log": false, "/run/traefik/access.log": false} {
		if spec, ok := paths.Problem("log", path, nil); !ok || (spec != nil) != refused {
			t.Errorf("%s: %v %v", path, spec, ok)
		}
	}
}

func TestSpecialFiles(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	paths, _ := rig(t, root, nil)
	pipe := filepath.Join(root, "pipe.mmdb")
	syscall.Mkfifo(pipe, 0o600)
	done := make(chan bool, 1)
	go func() {
		log, _ := paths.Problem("log", pipe, nil)
		db, _ := paths.Problem("geoip", pipe, nil)
		done <- log == nil && db != nil
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Error("a pipe is a database")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waits on a pipe")
	}
}

func TestARefusedSavedLogPathLosesNothingElse(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	put(t, root, "config/dynamic.yml", []byte("http:\n  middlewares:\n    a: {basicAuth: {usersFile: "+root+"/data/users}}\n"))
	for _, name := range []string{"data/users", "config/notification_queue.json", "config/monitor.json", "config/logs/access.log", "config/access.log"} {
		put(t, root, name, []byte("x\n"))
	}
	for name, refused := range map[string]bool{"data/users": true, "config/notification_queue.json": true, "config/monitor.json": true, "config/logs/access.log": false, "config/access.log": false} {
		path := filepath.Join(root, name)
		file := []byte("access_log_path: " + path + "\ndomains: [a.test]\ntraefik_api_url: http://t:8080\nunknown_key: kept\n")
		put(t, root, "config/manager.yml", file)
		paths, _ := rig(t, root, nil)
		s := paths.Store.Load()
		got, spec, ok := paths.Configured("log", s, nil)
		if !ok || (spec != nil) != refused || (got == "") != refused {
			t.Errorf("%s: %q %v %v", name, got, spec, ok)
		}
		domains, _ := s.Get("domains")
		if after, _ := os.ReadFile(filepath.Join(root, "config/manager.yml")); string(after) != string(file) || len(domains.([]any)) != 1 {
			t.Errorf("%s: the settings changed\n%s", name, after)
		}
		paths, _ = rig(t, root, map[string]string{"ACCESS_LOG_PATH": path})
		for _, saved := range []yamlrt.Map{s, {}} {
			if got, spec, ok := paths.Configured("log", saved, nil); got != path || spec != nil || !ok {
				t.Errorf("%s from the environment: %q %v", name, got, spec)
			}
		}
	}
}

func TestKeyFilesNamedInABrokenConfigStayProtected(t *testing.T) {
	for text, want := range map[string]string{
		"tls:\n  certificates:\n    - certFile: /k/a.pem\n      keyFile: '/k/b.key'\nx: [\n":         "/k/a.pem /k/b.key",
		"tls: {certificates: [{certFile: /k/a.pem, keyFile: \"/k/b.key\"}]\n":                        "/k/a.pem /k/b.key",
		"s:\n  rootCAs:\n    - /k/a.pem # one\n    # two\n    - /k/b.pem\n  other: /k/c.pem\nx: [\n": "/k/a.pem /k/b.pem",
		"accessLog:\n  filePath: /var/log/access.log\nx: [\n":                                        "",
		"certFile:\n  /k/a.pem\n\t- x\n":                                                             "/k/a.pem",
	} {
		path := filepath.Join(t.TempDir(), "c.yml")
		os.WriteFile(path, []byte(text), 0o600)
		found, ok := (&Rule{}).namedIn(path, settings.PathEnv{})
		var got []string
		for p := range found {
			got = append(got, p)
		}
		sort.Strings(got)
		if !ok || strings.Join(got, " ") != want {
			t.Errorf("%q: %v %v, want %s", text, got, ok, want)
		}
	}
}
