package routesapi

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func TestStateThatCannotBeReadIsNoData(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	big := filepath.Join(dir, "big")
	os.WriteFile(big, []byte(`{"a": "`+strings.Repeat("x", fileio.MaxStateRead)+`"}`), 0o600)
	small := filepath.Join(dir, "small")
	os.WriteFile(small, []byte(`{"routes": {}}`), 0o600)
	for _, p := range []string{fifo, big} {
		if m := readState(p); len(m) != 0 {
			t.Errorf("monitor.json %s: %v", filepath.Base(p), m)
		}
	}
	if m := readState(small); len(m) != 1 {
		t.Fatalf("small state: %v", m)
	}
	if m := readState(dir); len(m) != 0 {
		t.Fatalf("dir state: %v", m)
	}
}

func TestTheRouteCheckNamesARefusedLink(t *testing.T) {
	h := newEntityGate(t, "http: {}\n", "http: {}\n", "")
	os.WriteFile(filepath.Join(h.dir, "agents.yml"), []byte(`{"agents": [{"id": "a1", "name": "edge", "url": "https://127.0.0.1:1", "api_key": "k"}]}`), 0o600)
	for state, want := range map[string]bool{"weak": true, "up": false, "down": false} {
		os.WriteFile(filepath.Join(h.api.configDir(), "monitor.json"), []byte(`{"agents": {"a1": "`+state+`"}}`), 0o600)
		if w := h.do("GET", "/api/routes/health?agent_id=a1", "", nil); w.Code != 200 || strings.Contains(w.Body.String(), `"link":"refused"`) != want {
			t.Errorf("%s: %d %s", state, w.Code, w.Body)
		}
		if w := h.do("GET", "/api/routes/health", "", nil); strings.Contains(w.Body.String(), "link") {
			t.Errorf("the Host has no link: %s", w.Body)
		}
	}
}
