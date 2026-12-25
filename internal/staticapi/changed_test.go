package staticapi

import (
	"os"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func TestStaticFileChangedDuringASaveIsKept(t *testing.T) {
	r := newRig(t, "")
	r.onLog = func(line string) {
		if strings.Contains(line, "POST /api/static/config") {
			os.WriteFile(r.dir+"/traefik.yml", []byte("log: {level: DEBUG}\n"), 0o644)
		}
	}
	code, body := r.post("/api/static/config", map[string]any{"content": "log: {level: INFO}\n"})
	if code != 409 || !strings.Contains(r.read("traefik.yml"), "DEBUG") {
		t.Errorf("%d %v, file %q", code, body, r.read("traefik.yml"))
	}
}

func TestStaticSaveWaitsForTheLockAndGivesUp(t *testing.T) {
	r := newRig(t, "")
	unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", "config:local")
	if !ok {
		t.Fatal("lock")
	}
	code, body := r.post("/api/static/config", map[string]any{"content": "log: {level: INFO}\n"})
	unlock()
	if code != 503 || r.read("traefik.yml") != "log: {}\n" {
		t.Errorf("%d %v", code, body)
	}
	if code, body := r.post("/api/static/config", map[string]any{"content": "log: {level: INFO}\n"}); code != 200 {
		t.Errorf("after the release: %d %v", code, body)
	}
}

func TestAFailedPluginRenamePutsTheStaticConfigBack(t *testing.T) {
	r := newRig(t, "")
	static := "experimental:\n  plugins:\n    old: {moduleName: m}\n"
	r.write("traefik.yml", static)
	dynamic := "http:\n  middlewares:\n    a: {plugin: {old: {x: 1}}}   # mine\n"
	r.write("dynamic.yml", dynamic)
	r.onLog = func(line string) {
		if strings.Contains(line, "POST /api/static/config") {
			os.WriteFile(r.dir+"/dynamic.yml", []byte(dynamic+"# by hand\n"), 0o644)
		}
	}
	code, body := r.post("/api/static/config", map[string]any{"content": strings.Replace(static, "old", "new", 1)})
	if code < 400 || r.read("traefik.yml") != static || r.read("dynamic.yml") != dynamic+"# by hand\n" {
		t.Errorf("%d %v\n%s\n%s", code, body, r.read("traefik.yml"), r.read("dynamic.yml"))
	}
	r.onLog = nil
	r.write("dynamic.yml", dynamic)
	code, body = r.post("/api/static/config", map[string]any{"content": strings.Replace(static, "old", "new", 1)})
	if code != 200 || r.read("dynamic.yml") != strings.Replace(dynamic, "old:", "new:", 1) {
		t.Errorf("%d %v\n%s", code, body, r.read("dynamic.yml"))
	}
}

func TestABusyInstallWritesNothing(t *testing.T) {
	body := map[string]any{"static_yaml": "experimental:\n  plugins:\n    p: {moduleName: github.com/a/p, version: v1}\n", "middleware_yaml": ""}
	r := newRig(t, "")
	unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", "config:local")
	if !ok {
		t.Fatal("lock")
	}
	code, answer := r.post("/api/plugins/install", body)
	unlock()
	if code != 503 || r.read("traefik.yml") != "log: {}\n" {
		t.Errorf("held lock: %d %v", code, answer)
	}
	if code, answer := r.post("/api/plugins/install", body); code != 200 || !strings.Contains(r.read("traefik.yml"), "github.com/a/p") {
		t.Errorf("after the release: %d %v", code, answer)
	}
}
