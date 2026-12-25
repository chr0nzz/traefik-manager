package routesapi

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func raceV1(t *testing.T, h *entityGate, py string, edits int, step func(i int)) *routes.Dict {
	t.Helper()
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "race_v1.py"), h.cfg, fmt.Sprint(edits))
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+h.settings, "CONFIG_PATHS="+h.env["CONFIG_PATHS"], "BACKUP_DIR="+h.env["BACKUP_DIR"],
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
	for i := range edits / 2 {
		step(i)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("v1 helper: %v", err)
	}
	p, err := routes.ReadFile(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	http := p.Display.M["http"].(*routes.Dict)
	var lost []string
	for i := range edits {
		if name := fmt.Sprintf("py%d", i); !http.M["routers"].(*routes.Dict).Has(name) {
			lost = append(lost, name)
		}
	}
	if len(lost) > 0 {
		t.Errorf("edits of v1 lost: %s", strings.Join(lost, " "))
	}
	return p.Display
}

const raceBase = "http:\n  routers:\n    base: {rule: Host(`b`), service: s, middlewares: [m0]}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n  middlewares:\n    m0: {compress: {}}\n"

func TestMiddlewareEditsShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newEntityGate(t, raceBase, mwFileB, "")
	const n = 25
	cfg := raceV1(t, h, py, 2*n, func(i int) {
		if w := h.editMw(fmt.Sprintf("m%d", i), fmt.Sprintf("m%d", i+1), "compress: {}"); w.Code != 200 {
			t.Fatalf("rename %d: %d %s", i, w.Code, w.Body)
		}
		if w := h.saveMw(fmt.Sprintf("keep%d", i), "compress: {}"); w.Code != 200 {
			t.Fatalf("save %d: %d %s", i, w.Code, w.Body)
		}
	})
	http := cfg.M["http"].(*routes.Dict)
	mws := http.M["middlewares"].(*routes.Dict)
	for i := range n {
		if !mws.Has(fmt.Sprintf("keep%d", i)) {
			t.Errorf("keep%d lost", i)
		}
	}
	if got := fmt.Sprint(http.M["routers"].(*routes.Dict).M["base"].(*routes.Dict).M["middlewares"]); got != fmt.Sprintf("[m%d]", n) {
		t.Errorf("route uses %s", got)
	}
}
