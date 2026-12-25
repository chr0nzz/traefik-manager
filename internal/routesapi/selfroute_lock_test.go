package routesapi

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

const selfBody = `{"domain": "tm.example.com", "entry_point": "websecure"}`

func TestSelfRouteWithoutTheFileLockIsRefused(t *testing.T) {
	h := newHelpGate(t, "", nil)
	os.WriteFile(filepath.Join(h.dir, ".locks"), []byte("not a folder"), 0o600)
	before, _ := os.ReadFile(h.cfg)
	w := h.do("POST", "/api/settings/self-route", selfBody, nil)
	after, _ := os.ReadFile(h.cfg)
	if w.Code != 503 || string(before) != string(after) {
		t.Fatalf("Go answered %d or wrote without holding the file lock", w.Code)
	}
}

func TestSelfRouteWaitsForTheEditLock(t *testing.T) {
	h := newHelpGate(t, "", nil)
	unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
	if !ok {
		t.Fatal("lock")
	}
	done := make(chan int, 1)
	go func() { done <- h.do("POST", "/api/settings/self-route", selfBody, nil).Code }()
	select {
	case code := <-done:
		unlock()
		t.Fatalf("answered %d while v1 held the edit lock", code)
	case <-time.After(400 * time.Millisecond):
	}
	if b, _ := os.ReadFile(h.cfg); strings.Contains(string(b), "tm.example.com") {
		unlock()
		t.Fatal("wrote while the lock was held")
	}
	unlock()
	if code := <-done; code != 200 {
		t.Fatalf("after the lock: %d", code)
	}
	if b, _ := os.ReadFile(h.cfg); !strings.Contains(string(b), "Host(`tm.example.com`)") {
		t.Fatalf("not written: %s", b)
	}
}

func TestSelfRouteWritesShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newHelpGate(t, "", nil)
	const n = 30
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "race_v1.py"), h.cfg, fmt.Sprint(2*n))
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+h.settings, "CONFIG_PATHS="+h.cfg, "BACKUP_DIR="+h.env["BACKUP_DIR"],
		"SECRET_KEY="+h.env["SECRET_KEY"], "GIT_CONFIG_GLOBAL="+filepath.Join(h.dir, "gitconfig"))
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	lines := bufio.NewScanner(stdout)
	if !lines.Scan() || lines.Text() != "ready" {
		t.Fatalf("v1 helper did not start: %q", lines.Text())
	}
	fmt.Fprintln(stdin, "go")
	for i := range n {
		body := fmt.Sprintf(`{"domain": "tm%d.example.com", "router_name": "self%d", "entry_point": "web"}`, i, i)
		if w := h.do("POST", "/api/settings/self-route", body, nil); w.Code != 200 {
			t.Fatalf("self-route %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("v1 helper: %v", err)
	}
	p, err := routes.ReadFile(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	routers := p.Display.M["http"].(*routes.Dict).M["routers"].(*routes.Dict)
	var lost []string
	for i := range 2 * n {
		if !routers.Has(fmt.Sprintf("py%d", i)) {
			lost = append(lost, fmt.Sprintf("py%d", i))
		}
	}
	for i := range n {
		if !routers.Has(fmt.Sprintf("self%d", i)) {
			lost = append(lost, fmt.Sprintf("self%d", i))
		}
	}
	if len(lost) > 0 {
		t.Fatalf("lost updates: %v", lost)
	}
}
