package launcher

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheSecretKeyIsTheOneOfV1(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
	t.Setenv("SECRET_KEY", "")
	key, err := secretKey(&Config{AppDir: "/"})
	if err != nil || len(key) != 64 {
		t.Fatalf("new key: %q %v", key, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ".secret_key")); string(b) != string(key) {
		t.Fatal("key not written for v1 to read")
	}
	os.WriteFile(filepath.Join(dir, ".secret_key"), []byte("short"), 0o600)
	key, err = secretKey(&Config{AppDir: "/"})
	if err != nil || len(key) != 64 {
		t.Fatalf("short file: %q %v", key, err)
	}
	t.Setenv("SECRET_KEY", strings.Repeat("e", 40))
	key, err = secretKey(&Config{AppDir: "/"})
	if err != nil || string(key) != strings.Repeat("e", 40) {
		t.Fatalf("env key: %q %v", key, err)
	}
	t.Setenv("SECRET_KEY", "tiny")
	if _, err := secretKey(&Config{AppDir: "/"}); err == nil {
		t.Fatal("short SECRET_KEY accepted")
	}
}

func TestSettingsPathRelativeToApp(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	if SettingsPath("/app", get) != "/app/config/manager.json" {
		t.Fatal("default")
	}
	env["SETTINGS_PATH"] = "cfg/m.yml"
	if SettingsPath("/srv/tm", get) != "/srv/tm/cfg/m.yml" {
		t.Fatal("relative")
	}
}

func TestWarnLoggerLevel(t *testing.T) {
	var b bytes.Buffer
	l := NewLogger(&b)
	warnLogger(l).Printf("careful")
	if !strings.Contains(b.String(), "[WARNING] [traefik-manager] careful") {
		t.Fatalf("%q", b.String())
	}
}
