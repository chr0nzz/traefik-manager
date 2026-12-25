package launcher

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/startup"
	"github.com/chr0nzz/traefik-manager/internal/version/versiontest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const startKey = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="

type startCase struct {
	Case struct {
		Env     map[string]string `json:"env"`
		Manager *string           `json:"manager"`
		Mode    uint32            `json:"mode"`
		KeyMode uint32            `json:"keymode"`
	} `json:"case"`
	Log     [][2]string `json:"log"`
	Notes   []string    `json:"notes"`
	Manager *string     `json:"manager"`
	Mode    string      `json:"mode"`
	KeyMode string      `json:"keymode"`
}

type levelLines struct{ lines *[][2]string }

var lineHead = regexp.MustCompile(`^\S+ \S+ \[(\w+)\] \[traefik-manager\] `)

func (l levelLines) Write(b []byte) (int, error) {
	text := strings.TrimSuffix(string(b), "\n")
	if m := lineHead.FindStringSubmatch(text); m != nil {
		*l.lines = append(*l.lines, [2]string{m[1], text[len(m[0]):]})
	}
	return len(b), nil
}

var (
	startToken = regexp.MustCompile(`gAAAAA[A-Za-z0-9_\-=]+`)
	startHash  = regexp.MustCompile(`\$2b\$12\$[./A-Za-z0-9]{53}`)
	startPass  = regexp.MustCompile(`Password: \S+`)
	startProbe = regexp.MustCompile(`write-probe\.\d+`)
)

func startEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, name := range []string{"ADMIN_PASSWORD", "AUTH_ENABLED", "TRUSTED_PROXIES", "PROXY_FIX_HOPS", "BASE_PATH", "LOGIN_FAILURE_LIMIT", "OTP_FAILURE_LIMIT",
		"RESTART_LIMIT", "RESTART_TOTAL_LIMIT", "CONFIG_DIR", "CONFIG_PATH", "CONFIG_PATHS", "STATIC_CONFIG_PATH", "OIDC_ENABLED", "OIDC_REDIRECT_URI", "RESTART_METHOD",
		"OTP_ENCRYPTION_KEY", "SECRET_KEY", "TRAEFIK_API_URL", "TM_TRAEFIK_LABELS", "BACKUP_DIR", "SETTINGS_PATH"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
}

func startOnce(t *testing.T, c *Config, logger *log.Logger, mode string) error {
	t.Helper()
	parts := goHandlers(c, logger)
	parts.start.SecretKey, parts.start.TrustedDefault = []byte(strings.Repeat("k", 64)), mode
	return parts.start.Run()
}

func TestTheStartDoesAndLogsWhatV1Does(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "start.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	raw, _ := io.ReadAll(zr)
	var cases map[string]startCase
	if err := json.Unmarshal(versiontest.Ours(raw), &cases); err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile(filepath.Join("testdata", "start-narrow.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(versiontest.Ours(own), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 37 {
		t.Fatalf("%d cases", len(cases))
	}
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if os.Getuid() == 0 && strings.HasPrefix(name, "read-only") {
				t.Skip("root writes everywhere")
			}
			tmp := t.TempDir()
			for _, d := range []string{"config", "conf", "one", "locked"} {
				os.Mkdir(filepath.Join(tmp, d), 0o755)
			}
			for _, n := range []string{"dynamic.yml", "conf/a.yml", "conf/b.yml", "one/a.yml", "locked/dynamic.yml", "traefik.yml"} {
				os.WriteFile(filepath.Join(tmp, n), []byte("{}\n"), 0o644)
			}
			os.Chmod(filepath.Join(tmp, "locked"), 0o500)
			defer os.Chmod(filepath.Join(tmp, "locked"), 0o700)
			mode := func(m uint32) os.FileMode {
				if m == 0 {
					return 0o600
				}
				return os.FileMode(m)
			}
			key := filepath.Join(tmp, "config", ".otp_key")
			os.WriteFile(key, []byte(startKey), 0o600)
			os.Chmod(key, mode(c.Case.KeyMode))
			manager := filepath.Join(tmp, "config", "manager.yml")
			if c.Case.Manager != nil {
				os.WriteFile(manager, []byte(strings.ReplaceAll(*c.Case.Manager, "'@/", "'"+tmp+"/")), 0o600)
				os.Chmod(manager, mode(c.Case.Mode))
			}
			env := map[string]string{"SETTINGS_PATH": manager, "BACKUP_DIR": filepath.Join(tmp, "backups"), "TM_TRAEFIK_LABELS": "go"}
			if _, ok := c.Case.Env["CONFIG_DIR"]; !ok {
				env["CONFIG_PATHS"] = filepath.Join(tmp, "dynamic.yml")
			}
			for k, v := range c.Case.Env {
				env[k] = strings.ReplaceAll(v, "@/", tmp+"/")
			}
			startEnv(t, env)
			var lines [][2]string
			trusted := env["TM_TRUSTED_PROXIES_DEFAULT"]
			if err := startOnce(t, &Config{AppDir: root}, NewLogger(levelLines{&lines}), trusted); err != nil {
				t.Fatal(err)
			}
			clean := func(s string) string {
				s = startPass.ReplaceAllString(strings.ReplaceAll(s, tmp, "@"), "Password: PASSWORD")
				s = startProbe.ReplaceAllString(s, "write-probe.PID")
				return startHash.ReplaceAllString(startToken.ReplaceAllString(s, "TOKEN"), "HASH")
			}
			var got, want []string
			forms := 0
			for _, l := range lines {
				if strings.Contains(l[1], "as JSON") {
					forms++
				} else if l[1] != "Manager settings saved" {
					got = append(got, l[0]+" "+clean(l[1]))
				}
			}
			for _, l := range c.Log {
				want = append(want, l[0]+" "+l[1])
			}
			if forms > 1 {
				t.Errorf("%d lines about the JSON form: %v", forms, lines)
			}
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("log:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
			}
			text, err := os.ReadFile(manager)
			switch {
			case c.Manager == nil && !os.IsNotExist(err):
				t.Errorf("manager.yml was made: %s", text)
			case c.Manager != nil && !v1form.Same(clean(string(text)), *c.Manager):
				t.Errorf("manager.yml:\n got %s\nwant %s", clean(string(text)), *c.Manager)
			}
			perm := func(p string) string {
				st, err := os.Stat(p)
				if err != nil {
					return ""
				}
				return fmt.Sprintf("0o%o", st.Mode().Perm())
			}
			if perm(manager) != c.Mode || perm(key) != c.KeyMode {
				t.Errorf("modes %s %s, want %s %s", perm(manager), perm(key), c.Mode, c.KeyMode)
			}
			notes, _ := os.ReadFile(filepath.Join(tmp, "config", "notifications.yml"))
			for _, n := range c.Notes {
				if !strings.Contains(string(notes), n) {
					t.Errorf("%q is not told: %s", n, notes)
				}
			}
			if n := strings.Count(string(notes), `"msg"`); n != len(c.Notes) {
				t.Errorf("%d notifications, want %d: %s", n, len(c.Notes), notes)
			}
			before, had := os.ReadFile(manager)
			lines = nil
			if err := startOnce(t, &Config{AppDir: root}, NewLogger(levelLines{&lines}), trusted); err != nil {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(manager)
			if had == nil && !bytes.Equal(before, after) || strings.Contains(fmt.Sprint(lines), "Password: ") || strings.Contains(fmt.Sprint(lines), "signed out") {
				t.Errorf("the second start changes something: %v", lines)
			}
		})
	}
}

func startDir(t *testing.T, manager string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	path = filepath.Join(dir, "manager.yml")
	if manager != "" {
		os.WriteFile(path, []byte(manager), 0o600)
	}
	startEnv(t, map[string]string{"SETTINGS_PATH": path, "BACKUP_DIR": filepath.Join(dir, "backups"), "CONFIG_PATHS": filepath.Join(dir, "dynamic.yml"), "TM_TRAEFIK_LABELS": "go"})
	return dir, path
}

func TestTwoStartsAtTheSameTimeMakeOnePassword(t *testing.T) {
	_, path := startDir(t, "")
	logs := &lineLog{}
	done := make(chan error)
	var all []goParts
	for range 6 {
		all = append(all, goHandlers(&Config{AppDir: t.TempDir()}, log.New(logs, "", 0)))
	}
	unlock := fileio.Lock(path)
	for _, parts := range all {
		go func() { done <- parts.start.Run() }()
	}
	for end := time.Now().Add(10 * time.Second); strings.Count(logs.String(), "Auth Enabled:") < 6 && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	unlock()
	for range 6 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	shown := startPass.FindAllString(logs.String(), -1)
	text, _ := os.ReadFile(path)
	hashes := startHash.FindAllString(string(text), -1)
	if len(shown) != 1 || len(hashes) != 1 || !auth.CheckPassword(strings.TrimPrefix(shown[0], "Password: "), hashes[0]) {
		t.Errorf("%d passwords shown, %d stored", len(shown), len(hashes))
	}
}

func TestNoPasswordIsShownWhenItCannotBeStored(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	dir, path := startDir(t, "setup_complete: true\n")
	logs := &lineLog{}
	parts := goHandlers(&Config{AppDir: t.TempDir()}, log.New(logs, "", 0))
	before, _ := os.ReadFile(path)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	err := parts.start.Run()
	text, _ := os.ReadFile(path)
	if err == nil || strings.Contains(logs.String(), "Password: ") || string(text) != string(before) {
		t.Errorf("%v: %s", err, logs)
	}
}

func TestAStartWithSettingsNobodyCanReadChangesNothing(t *testing.T) {
	for name, text := range map[string]string{"broken": "domains: [\n", "a list": "- a\n", "a number out of range": "route_check_interval: .inf\n", "PIPE": ""} {
		for _, admin := range []string{"", "from-the-environment"} {
			dir, path := startDir(t, text)
			t.Setenv("ADMIN_PASSWORD", admin)
			if name == "PIPE" {
				syscall.Mkfifo(path, 0o600)
			}
			logs := &lineLog{}
			ran := make(chan error, 1)
			go func() {
				ran <- startOnce(t, &Config{AppDir: t.TempDir()}, log.New(logs, "", 0), "v1")
			}()
			select {
			case err := <-ran:
				if err != nil {
					t.Errorf("%s: the program stops: %v", name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s: waits", name)
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "*"+ownfile.BackupSuffix)); len(left) > 0 || strings.Contains(logs.String(), "PASSWORD\n") ||
				strings.Contains(logs.String(), "Password: ") || !strings.Contains(logs.String(), "keeping the existing configuration locked") {
				t.Errorf("%s: %v, %s", name, left, logs)
			}
			if name == "PIPE" {
				continue
			}
			if now, _ := os.ReadFile(path); string(now) != text {
				t.Errorf("%s: replaced by %q", name, now)
			}
		}
	}
}

func TestAStartReadsWhatV1Reads(t *testing.T) {
	_, path := startDir(t, "password_hash: x # mine\ttoo\noidc_client_secret: !!str hand-written\n")
	if err := startOnce(t, &Config{AppDir: t.TempDir()}, log.New(io.Discard, "", 0), "v1"); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(path); strings.Contains(string(now), "hand-written") || !strings.Contains(string(now), `"password_hash": "x"`) {
		t.Errorf("%s", now)
	}
}

func TestAgentsStillInManagerYmlAreNeverDropped(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	const text = "oidc_client_secret: plain\nagents:\n- {id: a1, name: edge, url: 'http://a1:8090', api_key: k}\n"
	dir, path := startDir(t, text)
	lock := filepath.Join(dir, "agents.yml.lock")
	os.Mkdir(lock, 0o700)
	t.Setenv("ADMIN_PASSWORD", "from-the-environment")
	parts := goHandlers(&Config{AppDir: t.TempDir()}, log.New(io.Discard, "", 0))
	if err := parts.start.Run(); err != nil {
		t.Fatal(err)
	}
	err := parts.start.Settings.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}})
	if now, _ := os.ReadFile(path); err == nil || !strings.Contains(err.Error(), "still holds agents") || string(now) != text {
		t.Errorf("%v: %s", err, now)
	}
	os.Remove(lock)
	if !parts.checks.owner.Monitor.Ready() {
		t.Fatal("the agents are not moved when they can be")
	}
	if err := parts.start.Settings.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}}); err != nil {
		t.Error(err)
	}
	now, _ := os.ReadFile(path)
	agents, _ := os.ReadFile(filepath.Join(dir, "agents.yml"))
	if strings.Contains(string(now), "client_secret: plain") || !strings.Contains(string(agents), `"a1"`) {
		t.Errorf("after the move: %s\n%s", now, agents)
	}
}

func TestTheJSONFormIsMadeOnceAtTheStart(t *testing.T) {
	fixtures, _ := filepath.Glob(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "*", "config"))
	if len(fixtures) < 18 {
		t.Fatalf("%d fixtures", len(fixtures))
	}
	loaded := func(path string) string {
		key, _ := os.ReadFile(filepath.Join(filepath.Dir(path), ".otp_key"))
		secrets := &auth.Secrets{ConfigDir: filepath.Dir(path), Getenv: func(string) string { return "" }}
		body, err := yamlrt.Marshal((&settings.Store{Path: path, Env: func(string) (string, bool) { return "", false }, Secrets: secrets}).Load())
		if err != nil || len(key) == 0 && strings.Contains(path, "1.17") {
			t.Fatal(err, len(key))
		}
		return string(body)
	}
	for _, fx := range fixtures {
		dir, path := startDir(t, "")
		copyTree(t, fx, dir)
		old, _ := os.ReadFile(path)
		before := loaded(path)
		var first []byte
		var logs lineLog
		for run := range 2 {
			if err := startOnce(t, &Config{AppDir: t.TempDir()}, log.New(&logs, "", 0), "v1"); err != nil {
				t.Fatalf("%s: %v", fx, err)
			}
			now, _ := os.ReadFile(path)
			if run == 1 && !bytes.Equal(now, first) {
				t.Errorf("%s: the second start changes the file", fx)
			}
			first = now
		}
		backups, _ := filepath.Glob(path + ownfile.BackupSuffix + "*")
		if len(backups) != 1 || !json.Valid(first) || strings.Count(logs.String(), "before storing it as JSON") < 1 {
			t.Fatalf("%s: %d backups, %.30q", fx, len(backups), first)
		}
		kept, _ := os.ReadFile(backups[0])
		if st, _ := os.Stat(backups[0]); st.Mode().Perm()&0o177 != 0 || !bytes.Equal(kept, old) {
			t.Errorf("%s: the backup is not the old file, or has mode %o", fx, st.Mode().Perm())
		}
		if after := loaded(path); after != before {
			t.Errorf("%s: other settings after the conversion", fx)
		}
	}
}
func TestTheReadyLineIsWrittenOnce(t *testing.T) {
	dir, _ := startDir(t, "password_hash: x\nsetup_complete: true\n")
	addr := freeAddr(t)
	logs := &lineLog{}
	c := &Config{Role: RoleHost, Network: "tcp", Address: addr, AppDir: t.TempDir(),
		GracefulAfter: 5 * time.Second, TestMonitor: "off"}
	code := make(chan int, 1)
	here, _ := os.Getwd()
	t.Chdir(here)
	go func() { code <- Run(c, log.New(logs, "", 0)) }()
	for end := time.Now().Add(15 * time.Second); !strings.Contains(logs.String(), startup.UpAndReady) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if resp, err := http.Get("http://" + addr + "/"); err == nil {
		resp.Body.Close()
	}
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	<-code
	if n := strings.Count(logs.String(), startup.UpAndReady); n != 1 || strings.Count(logs.String(), "Settings Path:") != 1 {
		t.Errorf("%d ready lines in %s: %s", n, dir, logs)
	}
}

func TestLogLevelHidesLowerLines(t *testing.T) {
	for level, want := range map[string]string{"": "iwe", "info": "iwe", "WARNING": "we", "error": "e", "odd": "iwe"} {
		var b strings.Builder
		l := NewLevelLogger(&b, level)
		l.Print("i")
		WarnLogger(l).Print("w")
		ErrorLogger(l).Print("e")
		got := ""
		for _, text := range strings.Split(strings.TrimSpace(b.String()), "\n") {
			got += text[len(text)-1:]
		}
		if got != want {
			t.Errorf("%q: %s, want %s", level, got, want)
		}
	}
}

func TestAFileThatCannotBecomeJSONIsToldOnceAndUsed(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	const text = "password_hash: x\nsetup_complete: true\n"
	dir, path := startDir(t, text)
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	logs := &lineLog{}
	parts := goHandlers(&Config{AppDir: t.TempDir()}, log.New(logs, "", 0))
	if err := parts.start.Run(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if !parts.checks.owner.Monitor.Ready() {
			t.Fatal("the background checks wait")
		}
	}
	if v, _ := parts.start.Settings.Load().Get("password_hash"); v != "x" {
		t.Errorf("password_hash %v", v)
	}
	if now, _ := os.ReadFile(path); string(now) != text || strings.Count(logs.String(), "manager.yml as JSON") != 1 {
		t.Errorf("%s\n%s", now, logs)
	}
}

func TestSecretsThatCannotBeEncryptedStopTheConversion(t *testing.T) {
	const text = "password_hash: x\nsetup_complete: true\noidc_client_secret: hand-written\n"
	_, path := startDir(t, text)
	t.Setenv("OTP_ENCRYPTION_KEY", "not-a-key")
	logs := &lineLog{}
	parts := goHandlers(&Config{AppDir: t.TempDir()}, log.New(logs, "", 0))
	if err := parts.start.Run(); err != nil {
		t.Fatal(err)
	}
	if !parts.checks.owner.Monitor.Ready() {
		t.Error("the background checks wait")
	}
	copies, _ := filepath.Glob(path + ownfile.BackupSuffix + "*")
	if now, _ := os.ReadFile(path); string(now) != text || len(copies) != 0 || strings.Count(logs.String(), "Could not re-encrypt the secrets in manager.yml") != 1 {
		t.Errorf("%s, copies %v\n%s", now, copies, logs)
	}
	t.Setenv("OTP_ENCRYPTION_KEY", startKey)
	if err := startOnce(t, &Config{AppDir: t.TempDir()}, log.New(logs, "", 0), "v1"); err != nil {
		t.Fatal(err)
	}
	now, _ := os.ReadFile(path)
	kept, err := os.ReadFile(path + ownfile.BackupSuffix)
	if !json.Valid(now) || err != nil || strings.Contains(string(now)+string(kept)+logs.String(), "hand-written") {
		t.Errorf("the next start: %v\n%s\n%s", err, now, kept)
	}
}

func TestBackToV1AndAgainKeepsBothFiles(t *testing.T) {
	const first, second = "password_hash: x\nsetup_complete: true\n", "password_hash: y\nsetup_complete: true\n"
	_, path := startDir(t, first)
	for _, text := range []string{first, second} {
		os.WriteFile(path, []byte(text), 0o600)
		for range 2 {
			if err := startOnce(t, &Config{AppDir: t.TempDir()}, log.New(io.Discard, "", 0), "v1"); err != nil {
				t.Fatal(err)
			}
		}
	}
	now, _ := os.ReadFile(path)
	a, _ := os.ReadFile(path + ownfile.BackupSuffix)
	b, _ := os.ReadFile(path + ownfile.BackupSuffix + "-1")
	copies, _ := filepath.Glob(path + ownfile.BackupSuffix + "*")
	if !json.Valid(now) || string(a) != first || string(b) != second || len(copies) != 2 {
		t.Errorf("%q %q %v", a, b, copies)
	}
}
