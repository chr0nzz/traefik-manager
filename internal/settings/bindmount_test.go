package settings

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestABindMountedSettingsFileIsSaved(t *testing.T) {
	const child = "TM_TEST_MOUNTED_SETTINGS"
	const text = "setup_complete: true\ndomains: [a.test]\nsession_epoch: 4\n"
	if path := os.Getenv(child); path != "" {
		if os.Rename(path, path+".moved") == nil {
			t.Fatal("this is no mounted file")
		}
		s := &Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: &auth.Secrets{ConfigDir: filepath.Dir(path), Getenv: func(string) string { return "" }}}
		for i, domain := range []string{"b.test", "a-much-longer-name.example.test", "c.test"} {
			if err := s.Update(Changes{{Key: "domains", Value: []any{domain}}}); err != nil {
				t.Fatal(err)
			}
			if got, _ := s.Load().Get("domains"); len(got.([]any)) != 1 || got.([]any)[0] != domain {
				t.Fatalf("change %d: %v", i, got)
			}
		}
		if epoch, err := s.BumpSessionEpoch(nil); err != nil || epoch != 5 {
			t.Fatalf("%d %v", epoch, err)
		}
		return
	}
	dir := t.TempDir()
	source, path := filepath.Join(dir, "on-the-host.yml"), filepath.Join(dir, "config", "manager.yml")
	os.Mkdir(filepath.Dir(path), 0o755)
	os.WriteFile(source, []byte(text), 0o600)
	os.WriteFile(path, nil, 0o600)
	cmd := exec.Command("unshare", "-rm", "sh", "-c", `mount --bind "$1" "$2" || exit 77; exec timeout 20 "$3" -test.run '^TestABindMountedSettingsFileIsSaved$' -test.v`, "sh", source, path, os.Args[0])
	cmd.Env = append(os.Environ(), child+"="+path)
	out, err := cmd.CombinedOutput()
	if err != nil && !strings.Contains(string(out), "=== RUN") {
		t.Skipf("no mounts here: %v %s", err, out)
	}
	now, _ := os.ReadFile(source)
	if err != nil || !strings.Contains(string(now), "c.test") || strings.Contains(string(now), "a-much-longer-name") {
		t.Fatalf("%v\n%s\n%s", err, out, now)
	}
	if left, _ := filepath.Glob(path + ".tmp*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
