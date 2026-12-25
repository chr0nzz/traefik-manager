package logsapi

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func TestOnlyRegularFilesAreLogs(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	writer, err := os.OpenFile(pipe, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.WriteString("from a pipe\n")
	for path, want := range map[string]error{pipe: fileio.ErrNotRegular, "/dev/zero": fileio.ErrNotRegular, dir: syscall.EISDIR, filepath.Join(dir, "no"): os.ErrNotExist} {
		done := make(chan error, 1)
		go func() { _, err := readLog(path, 10); done <- err }()
		select {
		case err := <-done:
			if !errors.Is(err, want) {
				t.Errorf("%s: %v, want %v", path, err, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: still reading", path)
		}
	}
}
