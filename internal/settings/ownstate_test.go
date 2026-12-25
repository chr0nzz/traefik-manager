package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCopiesOfOwnFilesAreOwnState(t *testing.T) {
	dir := t.TempDir()
	e := PathEnv{SettingsPath: filepath.Join(dir, "manager.yml"), AppDir: t.TempDir(), Getenv: func(string) string { return "" }}
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.Symlink(filepath.Join(dir, "agents.yml.before-json"), filepath.Join(dir, "sub", "link.log"))
	for name, want := range map[string]bool{"agents.yml.before-json": true, "agents.yml.before-json-3": true, "notifications.yml.corrupt-1": true, "agents.yml.tmp.12": true,
		"manager.yml.before-json": true, "manager.yml.before-json-1": true, "manager.yml.before-json-99": true, "manager.yml.before-json-2.tmp.1.7": true, "manager.yml.tmp.1.7": true,
		"sub/manager.yml.before-json-1": false, "sub/link.log": true, "routes.yml.before-json": false, "sub/agents.yml.before-json": false, "agents.yml.txt": false, "access.log": false} {
		path := filepath.Join(dir, name)
		if name != "sub/link.log" {
			os.WriteFile(path, []byte("x"), 0o600)
		}
		if got := e.IsOwnState(path); got != want {
			t.Errorf("%s: own state %v, want %v", name, got, want)
		}
		for _, kind := range []string{"log", "geoip"} {
			if refused := SavedPathProblem(kind, path, e) != nil; refused != want {
				t.Errorf("%s as a %s path: refused %v, want %v", name, kind, refused, want)
			}
		}
		for _, kind := range []string{"acme", "static"} {
			if spec := SavedPathProblem(kind, path, e); want && (spec == nil || spec.ID != "%(path)s is one of Traefik Manager's own files") {
				t.Errorf("%s as a %s path: %v", name, kind, spec)
			}
		}
	}
}
