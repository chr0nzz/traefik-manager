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

func TestSaveSharesTheLockAndLedgerWithV1(t *testing.T) {
	py := v1Python(t)
	h := newHelpGate(t, "", nil)
	const n = 30
	os.WriteFile(h.cfg, []byte("http:\n  routers:\n    base: {rule: Host(`b`), service: s}\n  services:\n    s:\n      loadBalancer:\n        servers:\n          - url: http://s\n"), 0o644)
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "race_v1.py"), h.cfg, fmt.Sprint(2*n), "ledger")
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
		body := fmt.Sprintf("serviceName=g%d&protocol=http&targetIp=10.0.0.%d&targetPort=80&insecureSkipVerify=true&headersPresetPresent=true&headersPresetEnabled=true", i, i)
		r := httptest.NewRequest("POST", "http://localhost/save", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4242"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Api-Key", helpKey)
		r.Header.Set("X-Requested-With", "fetch")
		w := httptest.NewRecorder()
		h.g.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("save g%d: %d %s", i, w.Code, w.Body.String())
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
	http := p.Display.M["http"].(*routes.Dict)
	routers := http.M["routers"].(*routes.Dict)
	transports := http.M["serversTransports"].(*routes.Dict)
	mws := http.M["middlewares"].(*routes.Dict)
	saved, _ := readSettings(h.settings)
	var wrong []string
	for i := range 2 * n {
		if !routers.Has(fmt.Sprintf("py%d", i)) {
			wrong = append(wrong, fmt.Sprintf("py%d lost", i))
		}
		if !strings.Contains(string(saved), fmt.Sprintf("  py%d-headers:", i)) {
			wrong = append(wrong, fmt.Sprintf("py%d ledger row lost", i))
		}
	}
	for i := range n {
		g := fmt.Sprintf("g%d", i)
		if !routers.Has(g) || !transports.Has(g+"-transport") || !mws.Has(g+"-headers") {
			wrong = append(wrong, g+" lost")
		}
		for _, key := range []string{"  tp::" + g + "-transport:", "  " + g + "-headers:"} {
			if !strings.Contains(string(saved), key) {
				wrong = append(wrong, g+" ledger row"+key+" lost")
			}
		}
	}
	if !routers.Has("base") || len(wrong) > 0 {
		t.Fatalf("lost updates: %v", wrong)
	}
}
