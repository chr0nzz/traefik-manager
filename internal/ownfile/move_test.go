package ownfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAFileMountedAloneIsNotMoved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my config")
	os.Mkdir(dir, 0o700)
	from, to := filepath.Join(dir, "manager.yml"), filepath.Join(dir, "manager.json")
	os.WriteFile(from, []byte("a: 1\n"), 0o600)
	real, _ := filepath.EvalSymlinks(dir)
	was := mounts
	t.Cleanup(func() { mounts = was })
	mounts = func() string {
		return "36 35 98:0 /x " + filepath.Dir(real) + `/my\040config/manager.yml rw - ext4 /dev/sda rw` + "\n"
	}
	if moved, err := Move(from, to); moved || !errors.Is(err, ErrMounted) {
		t.Errorf("%v %v", moved, err)
	}
	mounts = was
	if moved, err := Move(from, to); !moved || err != nil {
		t.Errorf("%v %v", moved, err)
	}
	if moved, err := Move(from, to); moved || err != nil {
		t.Errorf("again: %v %v", moved, err)
	}
	if done, err := (File{Path: to, Private: true}).Convert(); !done || err != nil {
		t.Errorf("%v %v", done, err)
	}
	if _, err := os.Stat(to + BackupSuffix); err == nil {
		t.Error("a second copy of the old text was made")
	}
}
