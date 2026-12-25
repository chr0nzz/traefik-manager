package routesapi

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const rawBody = `{"content": "http:\n  routers:\n    base: {rule: Host(` + "`changed`" + `), service: s}\n"}`

func TestRawSaveWithoutTheFileLockIsRefused(t *testing.T) {
	h := newHelpGate(t, "", nil)
	os.WriteFile(filepath.Join(h.dir, ".locks"), []byte("not a folder"), 0o600)
	before, _ := os.ReadFile(h.cfg)
	w := h.do("POST", "/api/routes/dynamic.yml::base/raw", rawBody, nil)
	after, _ := os.ReadFile(h.cfg)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "config folder") {
		t.Fatalf("answered %d %s without the file lock", w.Code, w.Body)
	}
	if string(before) != string(after) {
		t.Fatal("Go wrote without holding the file lock")
	}
}

func TestRawSaveReleasesTheLockWhenLoggingPanics(t *testing.T) {
	h := newHelpGate(t, "", log.New(panicWriter{}, "", 0))
	func() {
		defer func() { recover() }()
		h.do("POST", "/api/routes/dynamic.yml::base/raw", rawBody, nil)
	}()
	got := make(chan bool, 1)
	go func() {
		unlock, ok := fileio.StrictEditLock(h.settings, "config:local")
		if ok {
			unlock()
		}
		got <- ok
	}()
	select {
	case ok := <-got:
		if !ok {
			t.Fatal("lock could not be taken")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("lock still held after the request ended")
	}
}

type panicWriter struct{}

func (panicWriter) Write(p []byte) (int, error) { panic("log write failed") }
