package staticapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestASaveNeverFollowsANewLinkToOwnFiles(t *testing.T) {
	r := newRig(t, "")
	settings := r.read("manager.yml")
	swapped := false
	r.onLog = func(line string) {
		if strings.Contains(line, "Backup created") && !swapped {
			swapped = true
			os.Remove(filepath.Join(r.dir, "traefik.yml"))
			if err := os.Symlink(filepath.Join(r.dir, "manager.yml"), filepath.Join(r.dir, "traefik.yml")); err != nil {
				t.Error(err)
			}
		}
	}
	status, answer := r.post("/api/static/config", map[string]any{"content": "log:\n  level: DEBUG\n"})
	if !swapped || status != 500 || r.read("manager.yml") != settings {
		t.Errorf("swapped %v, %d %v", swapped, status, answer)
	}
}
