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
