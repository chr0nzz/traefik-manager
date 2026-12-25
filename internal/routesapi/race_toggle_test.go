package routesapi

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func TestToggleAndDeleteShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newHelpGate(t, "", nil)
	const n = 30
	var b strings.Builder
	b.WriteString("http:\n  routers:\n    base: {rule: Host(`b`), service: s}\n")
	for i := range n {
		fmt.Fprintf(&b, "    t%d: {rule: Host(`t%d`), service: ts%d}\n    d%d: {rule: Host(`d%d`), service: ds%d}\n", i, i, i, i, i, i)
	}
	b.WriteString("  services:\n    s:\n      loadBalancer:\n        servers:\n          - url: http://s\n")
	for i := range n {
		fmt.Fprintf(&b, "    ts%d: {loadBalancer: {servers: [{url: 'http://t'}]}}\n    ds%d: {loadBalancer: {servers: [{url: 'http://d'}]}}\n", i, i)
	}
	os.WriteFile(h.cfg, []byte(b.String()), 0o644)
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
	deadline := time.Now().Add(90 * time.Second)
	for i := range n {
		w := h.do("POST", fmt.Sprintf("/api/routes/t%d/toggle", i), `{"enable": false}`, nil)
		if w.Code != 200 {
			t.Fatalf("toggle t%d: %d %s", i, w.Code, w.Body.String())
		}
		r := httptest.NewRequest("POST", fmt.Sprintf("http://localhost/delete/d%d", i), strings.NewReader(""))
		r.RemoteAddr = "127.0.0.1:4242"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Api-Key", helpKey)
		r.Header.Set("X-Requested-With", "fetch")
		dw := httptest.NewRecorder()
		h.g.ServeHTTP(dw, r)
		if dw.Code != http.StatusOK {
			t.Fatalf("delete d%d: %d %s", i, dw.Code, dw.Body.String())
		}
		if time.Now().After(deadline) {
			t.Fatal("too slow")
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
	var wrong []string
	for i := range 2 * n {
		if !routers.Has(fmt.Sprintf("py%d", i)) {
			wrong = append(wrong, fmt.Sprintf("py%d lost", i))
		}
	}
	for i := range n {
		for _, name := range []string{fmt.Sprintf("t%d", i), fmt.Sprintf("d%d", i)} {
			if routers.Has(name) {
				wrong = append(wrong, name+" came back")
			}
		}
	}
	saved, _ := readSettings(h.settings)
	for i := range n {
		if !strings.Contains(string(saved), fmt.Sprintf("  t%d:\n", i)) {
			wrong = append(wrong, fmt.Sprintf("t%d snapshot lost", i))
		}
	}
	if !routers.Has("base") || len(wrong) > 0 {
		t.Fatalf("lost updates: %v", wrong)
	}
}
