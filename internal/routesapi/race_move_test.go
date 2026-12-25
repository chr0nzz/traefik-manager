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

func startV1Editor(t *testing.T, py string, h *helpGate, count int, configPaths string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(py, "-I", filepath.Join("testdata", "race_v1.py"), h.cfg, fmt.Sprint(count), "ledger")
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+h.settings, "CONFIG_PATHS="+configPaths, "BACKUP_DIR="+h.env["BACKUP_DIR"],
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
	return cmd
}

func (h *helpGate) doForm(path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:4242"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Api-Key", helpKey)
	r.Header.Set("X-Requested-With", "fetch")
	w := httptest.NewRecorder()
	h.g.ServeHTTP(w, r)
	return w
}

func postSave(t *testing.T, h *helpGate, body string) {
	t.Helper()
	w := h.doForm("/save", body)
	if w.Code != http.StatusOK {
		t.Fatalf("save %s: %d %s", body, w.Code, w.Body.String())
	}
}

func ledgerLost(t *testing.T, h *helpGate, rows []string) []string {
	t.Helper()
	saved, _ := readSettings(h.settings)
	var lost []string
	for _, r := range rows {
		if !strings.Contains(string(saved), "  "+r+":") {
			lost = append(lost, r)
		}
	}
	return lost
}

func TestSaveMovesShareTheLockWithV1(t *testing.T) {
	py := v1Python(t)
	h := newHelpGate(t, "", nil)
	other := filepath.Join(h.dir, "b.yml")
	os.WriteFile(other, []byte("http:\n  routers:\n    lan: {rule: Host(`l`), service: s}\n"), 0o644)
	paths := h.cfg + "," + other
	h.env["CONFIG_PATHS"] = paths
	const n = 25
	cmd := startV1Editor(t, py, h, 2*n, paths)
	deadline := time.Now().Add(120 * time.Second)
	for i := range n {
		create := fmt.Sprintf("serviceName=m%d&protocol=http&targetIp=10.0.0.%d&targetPort=80&configFile=dynamic.yml&insecureSkipVerify=true", i, i)
		postSave(t, h, create)
		move := fmt.Sprintf("serviceName=m%d&protocol=http&targetIp=10.0.1.%d&targetPort=80&isEdit=true&originalId=dynamic.yml::m%d&originalName=m%d"+
			"&configFile=b.yml&insecureSkipVerify=true&headersPresetPresent=true&headersPresetEnabled=true", i, i, i, i)
		postSave(t, h, move)
		if time.Now().After(deadline) {
			t.Fatal("too slow")
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("v1 helper: %v", err)
	}
	a, err := routes.ReadFile(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := routes.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	aRouters := a.Display.M["http"].(*routes.Dict).M["routers"].(*routes.Dict)
	bHTTP := b.Display.M["http"].(*routes.Dict)
	bRouters := bHTTP.M["routers"].(*routes.Dict)
	var wrong []string
	for i := range 2 * n {
		if !aRouters.Has(fmt.Sprintf("py%d", i)) {
			wrong = append(wrong, fmt.Sprintf("py%d lost", i))
		}
	}
	var rows []string
	for i := range 2 * n {
		rows = append(rows, fmt.Sprintf("py%d-headers", i))
	}
	for i := range n {
		m := fmt.Sprintf("m%d", i)
		if aRouters.Has(m) {
			wrong = append(wrong, m+" left in the old file")
		}
		if !bRouters.Has(m) {
			wrong = append(wrong, m+" not moved")
		}
		rows = append(rows, "tp::"+m+"-transport", m+"-headers")
	}
	for _, r := range ledgerLost(t, h, rows) {
		wrong = append(wrong, "ledger row "+r+" lost")
	}
	if !aRouters.Has("base") || !bRouters.Has("lan") || len(wrong) > 0 {
		t.Fatalf("lost updates: %v", wrong)
	}
}

func TestAgentSavesKeepV1LedgerRows(t *testing.T) {
	py := v1Python(t)
	f := newFakeAgent(t, agentRouter, 0)
	h := agentGate(t, map[string]string{"a1": f.srv.URL})
	const n = 25
	cmd := startV1Editor(t, py, h, 2*n, h.cfg)
	var rows []string
	for i := range n {
		body := fmt.Sprintf("serviceName=ag%d&protocol=http&targetIp=10.0.2.%d&targetPort=80&agent_id=a1&insecureSkipVerify=true", i, i)
		postSave(t, h, body)
		rows = append(rows, fmt.Sprintf("agent_a1::tp::ag%d-transport", i))
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("v1 helper: %v", err)
	}
	for i := range 2 * n {
		rows = append(rows, fmt.Sprintf("py%d-headers", i))
	}
	if lost := ledgerLost(t, h, rows); len(lost) > 0 || f.posts.Load() != n {
		t.Fatalf("lost ledger rows %v, agent posts %d want %d", lost, f.posts.Load(), n)
	}
}
