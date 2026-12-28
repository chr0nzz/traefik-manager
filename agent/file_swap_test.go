package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func swapFor(t *testing.T, victim string) {
	t.Helper()
	was := tempWritten
	t.Cleanup(func() { tempWritten = was })
	tempWritten = func(tmp string) {
		if err := os.Remove(tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, tmp); err != nil {
			t.Fatal(err)
		}
	}
}

func victimFile(t *testing.T) string {
	t.Helper()
	victim := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(victim, []byte("important"), 0o600); err != nil {
		t.Fatal(err)
	}
	return victim
}

func untouched(t *testing.T, victim string, uid uint32) {
	t.Helper()
	st, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := os.ReadFile(victim)
	if st.Mode().Perm() != 0o600 || st.Sys().(*syscall.Stat_t).Uid != uid || string(text) != "important" {
		t.Errorf("the target of the link changed: mode %o, owner %d, %q", st.Mode().Perm(), st.Sys().(*syscall.Stat_t).Uid, text)
	}
}

func TestAWriteNeverFollowsASwappedTemporaryFile(t *testing.T) {
	victim := victimFile(t)
	_, path := modeApp(t, 0o644)
	if os.Getuid() == 0 {
		if err := os.Chown(path, 1234, 1234); err != nil {
			t.Fatal(err)
		}
	}
	swapFor(t, victim)
	if err := atomicWrite(path, []byte("tcp: {}")); err == nil {
		t.Error("the write was reported as done")
	}
	untouched(t, victim, uint32(os.Getuid()))
	st, err := os.Lstat(path)
	if text, _ := os.ReadFile(path); err != nil || !st.Mode().IsRegular() || string(text) != "http: {}\n" {
		t.Errorf("the config file changed: %v %v %q", st, err, text)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".dynamic.yml.tmp-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestABackupNeverFollowsASwappedFile(t *testing.T) {
	victim := victimFile(t)
	a, path := modeApp(t, 0o644)
	swapFor(t, victim)
	if _, err := a.copyToBackup(path, "dynamic.yml"); err != nil {
		t.Fatal(err)
	}
	untouched(t, victim, uint32(os.Getuid()))
}

func TestABackupReadsAndMeasuresOneFile(t *testing.T) {
	a, path := modeApp(t, 0o600)
	other := filepath.Join(filepath.Dir(path), "open")
	if err := os.WriteFile(other, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	was := sourceRead
	t.Cleanup(func() { sourceRead = was })
	sourceRead = func() { _ = os.Rename(other, path) }
	if _, err := a.copyToBackup(path, "dynamic.yml"); err != nil {
		t.Fatal(err)
	}
	if kept := backupsOf(t, a); len(kept) != 1 || modeOf(t, kept[0]) != 0o600 {
		t.Errorf("a private file got an open backup: %v", kept)
	}
}

func TestABackupOfAPipeIsRefused(t *testing.T) {
	a, path := modeApp(t, 0o600)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.copyToBackup(path, "dynamic.yml"); err == nil {
		t.Error("a pipe was backed up")
	}
}

func TestNoModeOrOwnerIsSetThroughAPath(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, call := range []string{"os.Chmod(", "os.Chown(", "os.Lchown("} {
			if strings.Contains(string(src), call) {
				t.Errorf("%s uses %s", file, call)
			}
		}
	}
}
