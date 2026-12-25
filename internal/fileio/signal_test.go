package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func tree(t *testing.T, entries ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name, value, link := strings.Cut(e, " -> ")
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if link {
			err = os.Symlink(strings.ReplaceAll(value, "<R>", root), path)
		} else {
			err = os.WriteFile(path, []byte(name), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSignalFilesAreRegularFiles(t *testing.T) {
	root := tree(t, "kept", "there", "linked -> <R>/kept", "nowhere -> <R>/new", "folder/x", "signals -> <R>/folder")
	for _, name := range []string{"new.sig", "there", "signals/x", "signals/new"} {
		if err := WriteSignal(root+"/"+name, "restart", 0o644); err != nil || content(t, root+"/"+name) != "restart" {
			t.Errorf("%s: %v", name, err)
		}
	}
	past := time.Now().Add(-time.Hour)
	WriteSignal(root+"/empty", "", 0o644)
	os.Chtimes(root+"/empty", past, past)
	if err := WriteSignal(root+"/empty", "", 0o644); err != nil {
		t.Error(err)
	}
	if st, _ := os.Stat(root + "/empty"); time.Since(st.ModTime()) > time.Minute {
		t.Error("an empty signal file keeps its old time")
	}
	for _, name := range []string{"linked", "nowhere"} {
		if err := WriteSignal(root+"/"+name, "restart", 0o644); err == nil || !strings.Contains(err.Error(), "it is a link") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Lstat(root + "/new"); err == nil || content(t, root+"/kept") != "kept" {
		t.Error("the signal went through a link")
	}
	syscall.Mkfifo(root+"/pipe", 0o644)
	reader, err := os.OpenFile(root+"/pipe", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := WriteSignal(root+"/pipe", "restart", 0o644); !errors.Is(err, ErrNotRegular) {
		t.Errorf("a pipe: %v", err)
	}
	if WriteSignal(root+"/folder", "restart", 0o644) == nil {
		t.Error("a folder was used as a signal file")
	}
}
