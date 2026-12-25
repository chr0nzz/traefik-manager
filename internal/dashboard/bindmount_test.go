package dashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestABindMountedFileIsSavedInPlace(t *testing.T) {
	if file := os.Getenv("TM_BIND_MOUNTED"); file != "" {
		c := Config{Path: file}
		done := make(chan error, 1)
		go func() {
			if err := c.Convert(); err != nil {
				done <- err
				return
			}
			done <- c.Save("a2", group("three"))
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the save waits for its own lock")
		}
		return
	}
	dir := t.TempDir()
	source, file := filepath.Join(dir, "source.yml"), filepath.Join(dir, "dashboard.yml")
	os.WriteFile(source, []byte(goodFile), 0o644)
	os.WriteFile(file, nil, 0o644)
	probe := exec.Command("unshare", "-rm", "mount", "--bind", source, file)
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("no private mounts here: %v %s", err, out)
	}
	cmd := exec.Command("unshare", "-rm", "sh", "-c", `mount --bind "$1" "$2" && exec "$3" -test.run '^TestABindMountedFileIsSavedInPlace$' -test.v`, "sh", source, file, os.Args[0])
	cmd.Env = append(os.Environ(), "TM_BIND_MOUNTED="+file)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS") {
		t.Fatalf("%v\n%s", err, out)
	}
	raw := read(t, source)
	if !strings.HasPrefix(raw, "{\n") || !strings.Contains(raw, `"three"`) || !strings.Contains(raw, `"two"`) {
		t.Errorf("mounted file\n%s", raw)
	}
}
