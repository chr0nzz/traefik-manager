package settings

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLoadFromSeveralGoroutines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manager.yml")
	s := &Store{Path: path, Env: func(string) (string, bool) { return "", false }}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 20 {
				if (i+j)%2 == 0 {
					s.Load()
				} else {
					_ = s.Unreadable() == ""
				}
			}
		}()
	}
	os.WriteFile(path, []byte("auth_enabled: false\nroute_check_interval: .inf\n"), 0o600)
	wg.Wait()
	s.Load()
	if !strings.Contains(s.Unreadable(), "cannot be used") {
		t.Fatalf("unreadable %q", s.Unreadable())
	}
}

func TestUnreadableClearsWhenTheSameBytesReturn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manager.yml")
	s := &Store{Path: path, Env: func(string) (string, bool) { return "", false }}
	blob := []byte("auth_enabled: false\n")
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Load()
	if s.Unreadable() != "" {
		t.Fatalf("unreadable %q", s.Unreadable())
	}
	os.Remove(path)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	s.Load()
	if s.Unreadable() == "" {
		t.Fatal("directory read as settings")
	}
	os.Remove(path)
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Load()
	if s.Unreadable() != "" {
		t.Fatalf("after restore: unreadable %q", s.Unreadable())
	}
	if err := os.WriteFile(path, []byte("route_check_interval: .inf\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Load()
	if s.Unreadable() == "" {
		t.Fatal("bad value not reported")
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	s.Load()
	if s.Unreadable() != "" {
		t.Fatal("the reason is kept after the cached file returned")
	}
}

func TestOlderLoadDoesNotOverwriteNewerState(t *testing.T) {
	s := &Store{}
	s.applyState(2, loadState{})
	s.applyState(1, loadState{unreadable: "old read"})
	if u := s.Unreadable(); u != "" {
		t.Fatalf("older read won: %q", u)
	}
	s.applyState(3, loadState{unreadable: "new read"})
	if s.Unreadable() != "new read" {
		t.Fatal("newer read ignored")
	}
}
