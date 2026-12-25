package backupsapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
)

func exchange(t *testing.T, r *rig, target string) *bool {
	swapped := false
	r.onLog = func(line string) {
		if strings.Contains(line, "Backup created") && !swapped {
			swapped = true
			os.Remove(filepath.Join(r.dir, "dynamic.yml"))
			if err := os.Symlink(filepath.Join(r.dir, target), filepath.Join(r.dir, "dynamic.yml")); err != nil {
				t.Error(err)
			}
		}
	}
	return &swapped
}

func TestARestoreNeverFollowsANewLinkToOwnFiles(t *testing.T) {
	for _, target := range []string{"manager.yml", ".otp_key", "program"} {
		r := newRig(t, "", nil)
		r.write("backups/dynamic.yml"+stamp, "http: {}\n# old\n")
		if target != "manager.yml" {
			r.write(target, "kept")
		}
		before := r.read(target)
		swapped := exchange(t, r, target)
		status, _, text := r.do("POST", "/api/restore/dynamic.yml"+stamp, "")
		if !*swapped || status != 500 || r.read(target) != before || strings.Contains(text, "/proc/") {
			t.Errorf("%s: swapped %v, %d %s", target, *swapped, status, text)
		}
	}
}

func TestAGitRestoreNeverFollowsANewLinkToOwnFilesOrStores(t *testing.T) {
	for _, target := range []string{"manager.yml", "store.yml"} {
		r := newRig(t, "", map[string]string{"ACME_JSON_PATH": "<CFG>/store.yml"})
		r.write("store.yml", "{}")
		before := r.read(target)
		sha := r.commit(gitbackup.HostRepo, files("dynamic/dynamic.yml", "a: 1\n"))
		swapped := exchange(t, r, target)
		status, _, text := r.do("POST", restorePath+sha, "")
		if !*swapped || status != 500 || r.read(target) != before {
			t.Errorf("%s: swapped %v, %d %s", target, *swapped, status, text)
		}
	}
}
