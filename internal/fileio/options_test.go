package fileio

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestModeAndTimeOptions(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, c := range []struct {
		name  string
		had   os.FileMode
		opt   Options
		mode  os.FileMode
		moved bool
	}{
		{"new.yml", 0, Options{NewMode: 0o640, UmaskNew: true}, 0o640, true},
		{"old.yml", 0o600, Options{NewMode: 0o644, NewTimes: true}, 0o600, true},
		{"kept.yml", 0o604, Options{}, 0o604, false},
	} {
		path := filepath.Join(dir, c.name)
		if c.had != 0 {
			os.WriteFile(path, []byte("a"), c.had)
			os.Chmod(path, c.had)
			os.Chtimes(path, old, old)
		}
		if err := WriteThroughWith(path, []byte("b"), c.opt); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != c.mode || st.ModTime().Equal(old) == c.moved {
			t.Errorf("%s: %v %v %v", c.name, st.Mode(), st.ModTime(), err)
		}
	}
}

func TestLockedWritesLeaveNoLockFile(t *testing.T) {
	defer func(old func(string, string) error) { renameFile = old }(renameFile)
	renameFile = func(string, string) error { return syscall.EBUSY }
	for _, locked := range []bool{true, false} {
		dir := t.TempDir()
		path := filepath.Join(dir, "x.yml")
		os.WriteFile(path, []byte("a"), 0o644)
		if err := WriteThroughWith(path, []byte("b"), Options{Locked: locked}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		left, _ := os.ReadDir(dir)
		if string(b) != "b" || (len(left) == 1) != locked {
			t.Errorf("locked %v: %q, %d files", locked, b, len(left))
		}
	}
}
