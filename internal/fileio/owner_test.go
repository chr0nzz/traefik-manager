package fileio

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWriteThroughKeepsTheOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "traefik.yml")
	inode := func() uint64 {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Sys().(*syscall.Stat_t).Ino
	}
	otherOwner := func() {
		group := -1
		groups, _ := os.Getgroups()
		for _, g := range groups {
			if g != os.Getegid() && os.Chown(path, -1, g) == nil {
				group = g
				break
			}
		}
		if group < 0 {
			t.Skip("no second group to give the file to")
		}
	}
	gid := func() uint32 {
		st, _ := os.Stat(path)
		return st.Sys().(*syscall.Stat_t).Gid
	}
	os.WriteFile(path, []byte("a"), 0o640)
	otherOwner()
	want, before := gid(), inode()
	if err := WriteThrough(path, []byte("b"), nil); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if gid() != want || st.Mode().Perm() != 0o640 || inode() == before {
		t.Fatalf("group %d want %d, mode %o, same inode %v", gid(), want, st.Mode().Perm(), inode() == before)
	}
	defer func(old func(*os.File, int, int) error) { chown = old }(chown)
	chown = func(*os.File, int, int) error { return syscall.EPERM }
	before = inode()
	if err := WriteThrough(path, []byte("c"), nil); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "c" || gid() != want || inode() != before {
		t.Fatalf("%q, group %d want %d, same inode %v", b, gid(), want, inode() == before)
	}
	left, _ := os.ReadDir(filepath.Dir(path))
	if len(left) != 1 {
		t.Fatalf("%d files left", len(left))
	}
}
