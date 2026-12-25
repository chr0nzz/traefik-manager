package routesapi

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestListRefusesSettingsNobodyCanUse(t *testing.T) {
	for _, c := range []struct {
		name string
		yaml *string
		want bool
	}{
		{"missing", nil, true},
		{"plain", ptr("auth_enabled: false\n"), true},
		{"defaults", ptr("auth_enabled: false\nroute_check_interval: .inf\n"), false},
		{"negative-inf", ptr("auth_enabled: false\nnotifications_read_until: -.inf\n"), false},
		{"unparseable", ptr("x: [\n"), false},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		if c.yaml != nil {
			os.WriteFile(path, []byte(*c.yaml), 0o600)
		}
		a := &API{Settings: &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }}}
		if got := a.settingsReadable(); got != c.want {
			t.Errorf("%s: readable %v, want %v", c.name, got, c.want)
		}
	}
}

func value(s yamlrt.Map, key string) any {
	v, _ := setting(s, key)
	return v
}

func ptr(s string) *string { return &s }

func TestReadableSettingsComeFromOneLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	good := []byte("auth_enabled: false\ngit_backup_enabled: true\ngit_backup_auto_push: true\n")
	bad := []byte("x: [\n")
	os.WriteFile(path, good, 0o600)
	a := &API{Settings: &settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }}}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tmp := filepath.Join(dir, "next")
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			b := good
			if i%2 == 1 {
				b = bad
			}
			os.WriteFile(tmp, b, 0o600)
			os.Rename(tmp, path)
		}
	}()
	var wrong atomic.Int64
	deadline := time.Now().Add(1500 * time.Millisecond)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(deadline) {
				if s, ok := a.readableSettings(); ok && !settings.Truthy(value(s, "git_backup_auto_push")) {
					wrong.Add(1)
				}
			}
		}()
	}
	time.Sleep(1600 * time.Millisecond)
	close(stop)
	wg.Wait()
	if n := wrong.Load(); n > 0 {
		t.Fatalf("%d readable answers carried settings from another load", n)
	}
}
