package fileio

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestALockFileIsARegularFileAndNoLink(t *testing.T) {
	var logs bytes.Buffer
	LockWarn.Store(log.New(&logs, "", 0))
	defer LockWarn.Store(nil)
	for name, make := range map[string]func(lock, other string) error{
		"link to a file": func(lock, other string) error {
			os.WriteFile(other, []byte("keep"), 0o600)
			return os.Symlink(other, lock)
		},
		"link to nothing":  func(lock, other string) error { return os.Symlink(other, lock) },
		"link to a folder": func(lock, other string) error { return os.Symlink(filepath.Dir(other), lock) },
		"pipe":             func(lock, _ string) error { return syscall.Mkfifo(lock, 0o600) },
		"folder":           func(lock, _ string) error { return os.Mkdir(lock, 0o700) },
		"socket": func(lock, _ string) error {
			l, err := net.Listen("unix", lock)
			if err == nil {
				l.(*net.UnixListener).SetUnlinkOnClose(false)
				l.Close()
			}
			return err
		},
	} {
		dir, err := os.MkdirTemp("/tmp", "tm-lock-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		path, other := filepath.Join(dir, "x.yml"), filepath.Join(dir, "other")
		if err := make(path+".lock", other); err != nil {
			t.Fatal(name, err)
		}
		before, _ := os.ReadFile(other)
		logs.Reset()
		done := time.AfterFunc(10*time.Second, func() { panic(name + ": waits") })
		if _, err := OpenLock(path+".lock", 0o644); !errors.Is(err, ErrLockFile) {
			t.Errorf("%s: %v", name, err)
		}
		if _, ok := StrictLock(path); ok {
			t.Errorf("%s: strict lock taken", name)
		}
		Lock(path)()
		unlock, ok := TryLock(path)
		if !ok {
			t.Fatalf("%s: refused, a lock file that cannot be used never stopped it", name)
		}
		unlock()
		done.Stop()
		if after, err := os.ReadFile(other); string(after) != string(before) || (err == nil) != (name == "link to a file") {
			t.Errorf("%s: the target is %q, %v", name, after, err)
		}
		if n := strings.Count(logs.String(), "x.yml.lock is not used: it is a link or no regular file"); n != 1 {
			t.Errorf("%s: said %d times: %s", name, n, logs.String())
		}
	}
	settings := filepath.Join(t.TempDir(), "manager.yml")
	real := editLockPath(settings, "") + ".lock"
	os.Symlink(filepath.Join(t.TempDir(), "made"), real)
	if _, err := EditLockWithin(context.Background(), settings, "", time.Second); !errors.Is(err, ErrNoLock) {
		t.Errorf("edit lock: %v", err)
	}
	if target, _ := os.Readlink(real); exists(target) {
		t.Error("the edit lock made the target")
	}
}

func exists(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestALockWorksWhenTheFolderIsALink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "config")
	os.Symlink(dir, link)
	unlock, ok := StrictLock(filepath.Join(link, "x.yml"))
	if !ok {
		t.Fatal("refused")
	}
	f, _ := os.Open(filepath.Join(dir, "x.yml.lock"))
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Error("not locked")
	}
	f.Close()
	unlock()
}
