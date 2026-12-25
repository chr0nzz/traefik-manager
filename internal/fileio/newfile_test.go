package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func withNew(t *testing.T, link, rename func(string, string) error) {
	t.Helper()
	oldLink, oldRename := linkNew, renameNew
	t.Cleanup(func() { linkNew, renameNew = oldLink, oldRename })
	if link != nil {
		linkNew = link
	}
	if rename != nil {
		renameNew = rename
	}
}

func refuse(err error) func(string, string) error { return func(string, string) error { return err } }

func TestWriteNewNeverReplaces(t *testing.T) {
	for name, way := range map[string][2]func(string, string) error{
		"link":         {nil, refuse(syscall.EIO)},
		"rename":       {refuse(syscall.EPERM), nil},
		"neither":      {refuse(syscall.ENOTSUP), refuse(syscall.EINVAL)},
		"no such call": {refuse(syscall.ENOSYS), refuse(syscall.ENOSYS)},
	} {
		t.Run(name, func(t *testing.T) {
			withNew(t, way[0], way[1])
			dir := t.TempDir()
			path, victim := filepath.Join(dir, "copy"), filepath.Join(t.TempDir(), "victim")
			var made os.FileInfo
			afterWrite = func(tmp string) { made, _ = os.Stat(tmp) }
			defer func() { afterWrite = nil }()
			if err := WriteNew(path, []byte("old text"), 0o400, nil); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(path)
			if st, _ := os.Stat(path); string(b) != "old text" || st.Mode().Perm() != 0o400 {
				t.Errorf("%q mode %o", b, st.Mode().Perm())
			} else if whole := name == "link" || name == "rename"; os.SameFile(made, st) != whole {
				t.Errorf("is the synced temp file: %v, want %v", !whole, whole)
			}
			os.Symlink(victim, filepath.Join(dir, "link"))
			os.Mkdir(filepath.Join(dir, "folder"), 0o700)
			for _, taken := range []string{"copy", "link", "folder"} {
				if err := WriteNew(filepath.Join(dir, taken), []byte("new"), 0o600, nil); !errors.Is(err, os.ErrExist) {
					t.Errorf("%s: %v", taken, err)
				}
			}
			if b, _ := os.ReadFile(path); string(b) != "old text" {
				t.Errorf("replaced by %q", b)
			}
			if _, err := os.Lstat(victim); err == nil {
				t.Error("written through the link")
			}
			if left, _ := os.ReadDir(dir); len(left) != 3 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

func TestWriteNewShowsOnlyAWholeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml.before-json")
	oldSync := syncFolder
	defer func() { afterWrite, syncFolder = nil, oldSync }()
	seen, synced := 0, 0
	afterWrite = func(tmp string) {
		seen++
		b, _ := os.ReadFile(tmp)
		st, _ := os.Stat(tmp)
		if _, err := os.Lstat(path); err == nil || string(b) != "whole" || st.Mode().Perm() != 0o600 || !strings.HasPrefix(tmp, path+".tmp.") {
			t.Errorf("%s holds %q with mode %o, the name is there: %v", tmp, b, st.Mode().Perm(), err == nil)
		}
	}
	syncFolder = func(d string) error {
		synced++
		if left, _ := os.ReadDir(d); d != dir || len(left) != 1 || left[0].Name() != filepath.Base(path) {
			t.Errorf("synced %s with %v", d, left)
		}
		return syscall.EIO
	}
	if err := WriteNew(path, []byte("whole"), 0o600, nil); !errors.Is(err, syscall.EIO) {
		t.Errorf("a folder that is not on the disk: %v", err)
	}
	if seen != 1 || synced != 1 {
		t.Errorf("%d temp files, %d syncs", seen, synced)
	}
}
