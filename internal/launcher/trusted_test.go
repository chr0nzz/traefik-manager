package launcher

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func decide(t *testing.T, settings string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	mode := DecideTrustedDefault(settings, log.New(&buf, "", 0))
	return mode, buf.String()
}

func marker(settings string) string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(settings), TrustedDefaultFile))
	if err != nil {
		return "<none>"
	}
	return string(b)
}

func TestUpgradeFixturesKeepTheV1List(t *testing.T) {
	fixtures, _ := filepath.Glob(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "*", "config"))
	if len(fixtures) < 17 {
		t.Fatalf("%d fixtures", len(fixtures))
	}
	for _, fx := range fixtures {
		dir := filepath.Join(t.TempDir(), "config")
		copyTree(t, fx, dir)
		settings := filepath.Join(dir, "manager.yml")
		for run := range 2 {
			if mode, logs := decide(t, settings); mode != gate.TrustedDefaultV1 {
				t.Errorf("%s run %d: %s %s", fx, run, mode, logs)
			}
		}
		if marker(settings) != "v1\n" {
			t.Errorf("%s: marker %q", fx, marker(settings))
		}
	}
}

func TestFreshInstallIsNarrowAndStaysNarrow(t *testing.T) {
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing", "config")} {
		settings := filepath.Join(dir, "manager.yml")
		if mode, logs := decide(t, settings); mode != gate.TrustedDefaultNarrow || !strings.Contains(logs, "Stored the TRUSTED_PROXIES default") {
			t.Fatalf("fresh: %s %s", mode, logs)
		}
		if _, err := os.Stat(settings); err == nil {
			t.Fatal("manager.yml was created")
		}
		os.WriteFile(settings, []byte("password_hash: x\nsetup_complete: true\n"), 0o600)
		if mode, logs := decide(t, settings); mode != gate.TrustedDefaultNarrow || logs != "" {
			t.Fatalf("after setup the stored default flipped: %s %s", mode, logs)
		}
		if st, _ := os.Stat(filepath.Join(dir, TrustedDefaultFile)); st.Mode().Perm() != 0o600 {
			t.Fatalf("marker mode %v", st.Mode())
		}
	}
}

func TestStoredV1StaysV1(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "manager.yml")
	os.WriteFile(filepath.Join(dir, TrustedDefaultFile), []byte("v1\n"), 0o600)
	if mode, _ := decide(t, settings); mode != gate.TrustedDefaultV1 {
		t.Fatalf("stored v1 with no manager.yml: %s", mode)
	}
}

func TestDecisionFailsTowardTheV1List(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "manager.yml")
	m := filepath.Join(dir, TrustedDefaultFile)
	for _, bad := range []string{"", "wide\n", "narrow narrow\n", strings.Repeat("n", 100)} {
		os.WriteFile(m, []byte(bad), 0o600)
		if mode, logs := decide(t, settings); mode != gate.TrustedDefaultV1 || !strings.Contains(logs, "using the v1 TRUSTED_PROXIES default") {
			t.Errorf("%q: %s %s", bad, mode, logs)
		}
		if b, _ := os.ReadFile(m); string(b) != bad {
			t.Errorf("%q: marker rewritten", bad)
		}
	}
	os.Remove(m)
	os.Mkdir(m, 0o755)
	if mode, _ := decide(t, settings); mode != gate.TrustedDefaultV1 {
		t.Fatalf("marker directory: %s", mode)
	}
	os.Remove(m)
	syscall.Mkfifo(m, 0o600)
	if mode, _ := decide(t, settings); mode != gate.TrustedDefaultV1 {
		t.Fatalf("marker fifo: %s", mode)
	}
	os.Remove(m)
	if os.Geteuid() != 0 {
		os.WriteFile(settings, []byte("auth_enabled: true\n"), 0o000)
		if mode, logs := decide(t, settings); mode != gate.TrustedDefaultV1 || marker(settings) != "<none>" || !strings.Contains(logs, "cannot read") {
			t.Fatalf("unreadable manager.yml: %s %q %s", mode, marker(settings), logs)
		}
		os.Remove(settings)
		syscall.Mkfifo(settings, 0o600)
		if mode, _ := decide(t, settings); mode != gate.TrustedDefaultV1 {
			t.Fatalf("manager.yml fifo: %s", mode)
		}
		os.Remove(filepath.Join(dir, TrustedDefaultFile))
		os.Remove(settings)
		locked := filepath.Join(t.TempDir(), "locked")
		os.Mkdir(locked, 0o000)
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		if mode, logs := decide(t, filepath.Join(locked, "manager.yml")); mode != gate.TrustedDefaultV1 || !strings.Contains(logs, "using the v1 TRUSTED_PROXIES default") {
			t.Fatalf("unreadable config dir: %s %s", mode, logs)
		}
		ro := t.TempDir()
		os.Chmod(ro, 0o555)
		t.Cleanup(func() { os.Chmod(ro, 0o755) })
		for range 2 {
			if mode, logs := decide(t, filepath.Join(ro, "manager.yml")); mode != gate.TrustedDefaultNarrow || !strings.Contains(logs, "decided again on the next start") {
				t.Fatalf("read-only fresh: %s %s", mode, logs)
			}
		}
		os.Chmod(ro, 0o755)
		os.WriteFile(filepath.Join(ro, "manager.yml"), nil, 0o600)
		os.Chmod(ro, 0o555)
		for range 2 {
			if mode, _ := decide(t, filepath.Join(ro, "manager.yml")); mode != gate.TrustedDefaultV1 {
				t.Fatalf("read-only upgraded: %s", mode)
			}
		}
	}
}

func TestUncheckableSettingsPathUsesTheV1List(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, strings.Repeat("m", 300)+".yml")
	mode, logs := decide(t, settings)
	if mode != gate.TrustedDefaultV1 || !strings.Contains(logs, "cannot check") || marker(settings) != "<none>" {
		t.Fatalf("%s %q %s", mode, marker(settings), logs)
	}
}

func TestMarkerDoesNotFollowAPlantedSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(outside, []byte("keep"), 0o600)
	link := filepath.Join(dir, TrustedDefaultFile)
	os.Symlink(outside, link)
	mode, _ := decide(t, filepath.Join(dir, "manager.yml"))
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Fatal("wrote through a symlink")
	}
	if mode != gate.TrustedDefaultV1 {
		t.Fatalf("a symlink to a non-marker file: %s", mode)
	}
	os.Remove(link)
	os.Symlink(filepath.Join(dir, "nowhere"), link)
	mode, _ = decide(t, filepath.Join(dir, "manager.yml"))
	if _, err := os.Stat(filepath.Join(dir, "nowhere")); err == nil {
		t.Fatal("created the symlink target")
	}
	if mode != gate.TrustedDefaultV1 || marker(filepath.Join(dir, "manager.yml")) != "<none>" {
		t.Fatalf("dangling symlink: %s", mode)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced")
	}
	for _, body := range []string{"narrow\n", "v1\n"} {
		os.Remove(link)
		os.WriteFile(outside, []byte(body), 0o600)
		os.Symlink(outside, link)
		mode, logs := decide(t, filepath.Join(dir, "manager.yml"))
		if mode != gate.TrustedDefaultV1 || !strings.Contains(logs, "is a symlink") {
			t.Fatalf("symlink to %q: %s %s", body, mode, logs)
		}
		if b, _ := os.ReadFile(outside); string(b) != body {
			t.Fatal("wrote through a symlink")
		}
	}
}

func TestEarlierV1StateKeepsTheV1List(t *testing.T) {
	names := append([]string{"manager.yml.lock", ".secret_key.12.tmp", "notifications.yml.lock", "monitor.json.tmp.7",
		"crowdsec-decisions.json.lock", "agents.yml.tmp.1.2"}, "manager.yml", ".secret_key", ".otp_key", "agents.yml",
		"dashboard.yml", "notifications.yml", "notification_queue.json", "templates.yml", "monitor.json", ".monitor.lock", "manager.json", "agents.json",
		"dashboard.json", "notifications.json", "templates.json",
		"crowdsec-decisions.json", "crowdsec-alerts.json", ".rate_limits.json", ".geoip.lock", "traefik-manager-self.yml",
		"cache", "geoip", "backups")
	for _, name := range names {
		for _, isDir := range []bool{false, true} {
			dir := t.TempDir()
			p := filepath.Join(dir, name)
			if isDir {
				os.Mkdir(p, 0o755)
			} else {
				os.WriteFile(p, nil, 0o600)
			}
			settings := filepath.Join(dir, "manager.yml")
			if name == "manager.yml" {
				settings = filepath.Join(dir, "other.yml")
			}
			mode, logs := decide(t, settings)
			if mode != gate.TrustedDefaultV1 || marker(settings) != "v1\n" {
				t.Errorf("%s dir=%v: %s %q %s", name, isDir, mode, marker(settings), logs)
			}
		}
	}
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "custom.yml.lock"), nil, 0o600)
	if mode, _ := decide(t, filepath.Join(dir, "custom.yml")); mode != gate.TrustedDefaultV1 {
		t.Errorf("custom SETTINGS_PATH lock: %s", mode)
	}
}

func TestUnrelatedFilesStayNarrow(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"dynamic.yml", "traefik.yml", "acme.json", "cachefile", "managers.yml", "README"} {
		os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}
	if mode, logs := decide(t, filepath.Join(dir, "manager.yml")); mode != gate.TrustedDefaultNarrow {
		t.Fatalf("%s %s", mode, logs)
	}
}

func TestUnlistableConfigDirUsesTheV1List(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root lists any folder")
	}
	dir := filepath.Join(t.TempDir(), "config")
	os.Mkdir(dir, 0o755)
	os.Chmod(dir, 0o311)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	mode, logs := decide(t, filepath.Join(dir, "manager.yml"))
	if mode != gate.TrustedDefaultV1 || !strings.Contains(logs, "cannot check") {
		t.Fatalf("%s %s", mode, logs)
	}
}

func TestTrustedDefaultIsDecidedBeforeTheSecretKey(t *testing.T) {
	src, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	d, k := strings.Index(string(src), "DecideTrustedDefault("), strings.Index(string(src), "secretKey(c)")
	if d < 0 || k < 0 || d > k {
		t.Fatalf("DecideTrustedDefault at %d, secretKey at %d", d, k)
	}
}
