package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func modeApp(t *testing.T, mode os.FileMode) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dynamic.yml")
	if err := os.WriteFile(path, []byte("http: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return &App{cfg: &Config{ConfigPath: dir, BackupDir: t.TempDir()}}, path
}

func saveConfig(t *testing.T, a *App, name, content string) {
	t.Helper()
	rec := httptest.NewRecorder()
	body := `{"name": "` + name + `", "content": "` + content + `"}`
	a.configsWriteHandler(rec, httptest.NewRequest(http.MethodPost, "/api/configs", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func backupsOf(t *testing.T, a *App) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(a.backupDir(), "*.bak"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAWriteKeepsTheModeOfAFileAndItsBackup(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o640, 0o644} {
		a, path := modeApp(t, mode)
		saveConfig(t, a, "dynamic.yml", "tcp: {}")
		if got := modeOf(t, path); got != mode {
			t.Errorf("file is %o, want %o", got, mode)
		}
		kept := backupsOf(t, a)
		if len(kept) != 1 || modeOf(t, kept[0]) != mode {
			t.Errorf("backups %v do not have mode %o", kept, mode)
		}
		if now, _ := os.ReadFile(path); string(now) != "tcp: {}" {
			t.Errorf("content is %q", now)
		}
	}
}

func TestANewFileCanBeReadByTraefik(t *testing.T) {
	a, path := modeApp(t, 0o600)
	saveConfig(t, a, "new.yml", "tcp: {}")
	if got := modeOf(t, filepath.Join(filepath.Dir(path), "new.yml")); got != 0o644 {
		t.Errorf("a new file is %o", got)
	}
}

func TestAWriteKeepsTheOwnerOfAFile(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only root can change the owner")
	}
	a, path := modeApp(t, 0o600)
	if err := os.Chown(path, 1234, 2345); err != nil {
		t.Fatal(err)
	}
	saveConfig(t, a, "dynamic.yml", "tcp: {}")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if sys := st.Sys().(*syscall.Stat_t); sys.Uid != 1234 || sys.Gid != 2345 || st.Mode().Perm() != 0o600 {
		t.Errorf("owner is %d:%d, mode %o", sys.Uid, sys.Gid, st.Mode().Perm())
	}
}

func TestSavesInOneSecondKeepEveryBackup(t *testing.T) {
	a, _ := modeApp(t, 0o644)
	want := map[string]bool{"http: {}\n": true, "a: 1": true, "b: 1": true}
	for _, content := range []string{"a: 1", "b: 1", "c: 1"} {
		saveConfig(t, a, "dynamic.yml", content)
	}
	for _, path := range backupsOf(t, a) {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		delete(want, string(text))
	}
	if len(want) != 0 {
		t.Errorf("no backup of %v", want)
	}
}

func TestARestoredFileGetsTheModeOfItsBackup(t *testing.T) {
	a, path := modeApp(t, 0o600)
	saveConfig(t, a, "dynamic.yml", "tcp: {}")
	kept := backupsOf(t, a)
	if len(kept) != 1 {
		t.Fatalf("backups are %v", kept)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	a.restoreHandler(rec, httptest.NewRequest(http.MethodPost, "/api/restore/"+filepath.Base(kept[0]), nil))
	if rec.Code != http.StatusOK || modeOf(t, path) != 0o600 {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestABackupOfEverythingKeepsModesAndEarlierBackups(t *testing.T) {
	a, _ := modeApp(t, 0o600)
	saveConfig(t, a, "dynamic.yml", "tcp: {}")
	names, err := a.createBackup()
	if err != nil || len(names) != 1 {
		t.Fatalf("got %v %v", names, err)
	}
	kept := backupsOf(t, a)
	if len(kept) != 2 {
		t.Fatalf("backups are %v", kept)
	}
	for _, path := range kept {
		if modeOf(t, path) != 0o600 {
			t.Errorf("%s is %o", path, modeOf(t, path))
		}
	}
}
