package fileio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEditLockWithinWaitsAndGivesUp(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "manager.yml")
	first, err := EditLockWithin(context.Background(), settings, "config:local", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := EditLockWithin(context.Background(), settings, "config:local", 80*time.Millisecond); !errors.Is(err, ErrBusy) || time.Since(start) > time.Second {
		t.Fatalf("held lock: %v after %v", err, time.Since(start))
	}
	other, err := EditLockWithin(context.Background(), settings, "config:agent:a", time.Second)
	if err != nil {
		t.Fatalf("another scope waits: %v", err)
	}
	other()
	time.AfterFunc(50*time.Millisecond, first)
	second, err := EditLockWithin(context.Background(), settings, "config:local", 2*time.Second)
	if err != nil {
		t.Fatalf("after the release: %v", err)
	}
	second()
	third, err := EditLockWithin(context.Background(), settings, "config:local", 2*time.Second)
	if err != nil {
		t.Fatalf("a waiter that gave up keeps the lock: %v", err)
	}
	third()
	os.RemoveAll(filepath.Join(filepath.Dir(settings), ".locks"))
	os.WriteFile(filepath.Join(filepath.Dir(settings), ".locks"), []byte("x"), 0o600)
	if _, err := EditLockWithin(context.Background(), settings, "config:local", time.Second); !errors.Is(err, ErrNoLock) {
		t.Fatalf("no lock folder: %v", err)
	}
}

func TestEditLockWithinWaitsWhileTheQueueMoves(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "manager.yml")
	const wait, hold, n = 150 * time.Millisecond, 60 * time.Millisecond, 8
	errs := make(chan error, n)
	for range n {
		go func() {
			unlock, err := EditLockWithin(context.Background(), settings, "config:local", wait)
			if err == nil {
				time.Sleep(hold)
				unlock()
			}
			errs <- err
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatalf("a moving queue gave up: %v", err)
		}
	}
}
