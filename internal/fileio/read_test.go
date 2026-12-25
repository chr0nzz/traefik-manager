package fileio

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestReadRegularRefusesSpecialAndLargeFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := ReadRegular(fifo, 10); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRegular) {
			t.Fatalf("fifo: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading a fifo blocked")
	}
	if _, err := ReadRegular("/dev/zero", 10); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("device: %v", err)
	}
	big := filepath.Join(dir, "big")
	os.WriteFile(big, make([]byte, 11), 0o600)
	if _, err := ReadRegular(big, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large: %v", err)
	}
	if b, err := ReadRegular(big, 11); err != nil || len(b) != 11 {
		t.Fatalf("at limit: %d %v", len(b), err)
	}
	link := filepath.Join(dir, "link")
	os.Symlink(big, link)
	if b, err := ReadRegular(link, 11); err != nil || len(b) != 11 {
		t.Fatalf("symlink to a file: %d %v", len(b), err)
	}
	if _, err := ReadRegular(dir, 10); !errors.Is(err, syscall.EISDIR) || errors.Is(err, ErrNotRegular) {
		t.Fatalf("dir: %v", err)
	}
	if _, err := ReadRegular(filepath.Join(dir, "none"), 10); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if MaxStateRead != 16<<20 {
		t.Fatal("limit is not 16 MiB")
	}
}
