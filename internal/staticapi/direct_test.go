package staticapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const apiKey = "tm_static_key_0123456789abcdef"

type fakeGit struct {
	backupsapi.Git
	mu     sync.Mutex
	pushes []string
	files  []string
}

func (g *fakeGit) Push(ctx context.Context, repo string, rem gitbackup.Remote, ch gitbackup.Change) gitbackup.Outcome {
	set, err := ch.Files(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pushes = append(g.pushes, ch.Message)
	for _, f := range set.Files {
		g.files = append(g.files, f.Path+"="+string(f.Data))
	}
	return gitbackup.Outcome{Err: err}
}

type rig struct {
	t    *testing.T
	dir  string
	api  *API
	gate *gate.Gate
	git  *fakeGit
	env  map[string]string
	mu   sync.Mutex
	logs strings.Builder

	onLog func(line string)
}

func (r *rig) Write(p []byte) (int, error) {
	if r.onLog != nil {
		r.onLog(string(p))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.logs.Write(p)
}

func newRig(t *testing.T, extra string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir(), git: &fakeGit{}}
	sum := sha256.Sum256([]byte(apiKey))
	r.write("manager.yml", "setup_complete: true\nauth_enabled: true\npassword_hash: x\napi_keys:\n- {id: k1, name: s, hash: 'sha256:"+
		hex.EncodeToString(sum[:])+"', preview: tm_s, created_at: '2025-12-01 10:00'}\n"+extra)
	r.write("dynamic.yml", "http: {}\n")
	r.write("traefik.yml", "log: {}\n")
	env := map[string]string{"SETTINGS_PATH": r.dir + "/manager.yml", "CONFIG_PATHS": r.dir + "/dynamic.yml", "BACKUP_DIR": r.dir + "/backups",
		"STATIC_CONFIG_PATH": r.dir + "/traefik.yml", "SECRET_KEY": "static-secret-key-0123456789abcdef01"}
	r.env = env
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	getenv := func(k string) string { return env[k] }
	out := log.New(r, "", 0)
	store := &settings.Store{Path: r.dir + "/manager.yml", Env: lookup, Secrets: &auth.Secrets{ConfigDir: r.dir, Getenv: getenv}, Info: out, Warn: out}
	notes := &notify.Store{Path: r.dir + "/notifications.yml", Settings: store, Info: out, Warn: out}
	routes := &routesapi.API{Settings: store, Lookup: lookup, AppDir: r.dir, Notify: notes, Reach: reach.Default()}
	backups := &backupsapi.API{Settings: store, Lookup: lookup, AppDir: r.dir, Notify: notes, Agents: routes, Git: r.git}
	r.api = &API{Settings: store, Paths: &settings.Paths{Store: store, AppDir: r.dir}, Notify: notes, Routes: routes, Backups: backups}
	g, err := gate.New(gate.Config{AppDir: r.dir, SecretKey: []byte(env["SECRET_KEY"]), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: r.api.Handlers(), Rates: &auth.RateStore{ConfigDir: r.dir}, Info: out, Warn: out, Error: out})
	if err != nil {
		t.Fatal(err)
	}
	r.gate = g
	return r
}

func (r *rig) write(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(b)
}

func (r *rig) post(path string, body map[string]any) (int, map[string]any) {
	raw, _ := json.Marshal(body)
	return r.send(path, string(raw))
}

func (r *rig) send(path, raw string) (int, map[string]any) {
	q := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(raw))
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("X-Api-Key", apiKey)
	w := httptest.NewRecorder()
	r.gate.ServeHTTP(w, q)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (r *rig) backups() int {
	entries, _ := os.ReadDir(r.dir + "/backups")
	return len(entries)
}

const push = "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://git.example.test/r.git\n"

func (r *rig) settle() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if !r.api.Backups.WaitForPushes(ctx) {
		r.t.Fatal("a push did not finish")
	}
}

func TestSaveForAnAgentNeverTouchesTheHostFile(t *testing.T) {
	r := newRig(t, push)
	for _, path := range []string{"?server=edge", "?agent_id=edge", "?server=%FF", "?server=&server=edge", "?a=%zz&server=edge"} {
		for _, content := range []any{"api: {}", "a: [", "", 5} {
			code, body := r.post("/api/static/config"+path, map[string]any{"content": content})
			if code != 400 || body["error"] != hostOnly {
				t.Errorf("%s %v: %d %v", path, content, code, body)
			}
		}
	}
	for _, raw := range []string{"{", "", "[]", "\xff", `{"content": "\ud83d"}`, `{"content": NaN}`} {
		if code, _ := r.send("/api/static/config?server=edge", raw); code != 400 {
			t.Errorf("%q: %d", raw, code)
		}
	}
	for _, key := range []string{"server", "agent_id"} {
		if code, _ := r.post("/api/static/config", map[string]any{"content": "api: {}", key: "edge"}); code != 400 {
			t.Errorf("%s in the body: %d", key, code)
		}
	}
	r.settle()
	if r.read("traefik.yml") != "log: {}\n" || r.backups() != 0 || len(r.git.pushes) != 0 {
		t.Fatalf("file %q, %d backups, pushes %v", r.read("traefik.yml"), r.backups(), r.git.pushes)
	}
}

func TestSavePushesToGitOnce(t *testing.T) {
	r := newRig(t, push)
	if code, body := r.post("/api/static/config", map[string]any{"content": "api: {}\n"}); code != 200 || body["ok"] != true {
		t.Fatalf("%d %v", code, body)
	}
	r.settle()
	if len(r.git.pushes) != 1 || !strings.Contains(r.git.pushes[0], "static config save") || !strings.Contains(strings.Join(r.git.files, "|"), "traefik.yml=api: {}") {
		t.Fatalf("pushes %v, files %v", r.git.pushes, r.git.files)
	}
	for _, content := range []string{"", "text", "- a"} {
		if code, _ := r.post("/api/static/config", map[string]any{"content": content}); code != 400 {
			t.Errorf("%q: %d", content, code)
		}
	}
	r.settle()
	if len(r.git.pushes) != 1 || r.read("traefik.yml") != "api: {}" || r.backups() != 1 {
		t.Fatalf("after refused saves: pushes %v, file %q, %d backups", r.git.pushes, r.read("traefik.yml"), r.backups())
	}
	off := newRig(t, "")
	off.post("/api/static/config", map[string]any{"content": "api: {}"})
	off.settle()
	if len(off.git.pushes) != 0 {
		t.Fatalf("pushed while git backup is off: %v", off.git.pushes)
	}
}

func TestSaveWithoutBackupWritesNothing(t *testing.T) {
	r := newRig(t, push)
	r.write("backups", "a file where the folder should be")
	r.post("/api/static/config", map[string]any{"content": "api: {}"})
	r.settle()
	if r.read("traefik.yml") != "log: {}\n" || len(r.git.pushes) != 0 {
		t.Fatalf("file %q, pushes %v", r.read("traefik.yml"), r.git.pushes)
	}
}

func TestSaveRefusesTraefikManagersOwnFiles(t *testing.T) {
	r := newRig(t, "")
	before := r.read("manager.yml")
	os.Remove(r.dir + "/traefik.yml")
	if err := os.Symlink(r.dir+"/manager.yml", r.dir+"/traefik.yml"); err != nil {
		t.Fatal(err)
	}
	if code, _ := r.post("/api/static/config", map[string]any{"content": "auth_enabled: false"}); code != 403 {
		t.Fatalf("%d", code)
	}
	if r.read("manager.yml") != before {
		t.Fatal("manager.yml was written")
	}
}

func TestSaveWaitsForOtherEdits(t *testing.T) {
	r := newRig(t, "")
	unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", "config:local")
	if !ok {
		t.Fatal("no lock")
	}
	done := make(chan int)
	go func() {
		code, _ := r.post("/api/static/config", map[string]any{"content": "api: {}"})
		done <- code
	}()
	select {
	case code := <-done:
		t.Fatalf("saved while another edit held the lock: %d", code)
	case <-time.After(150 * time.Millisecond):
	}
	if r.read("traefik.yml") != "log: {}\n" {
		t.Fatal("written while locked")
	}
	unlock()
	if code := <-done; code != 200 {
		t.Fatalf("%d", code)
	}
}

func TestTheLockIsHeldUntilTheFileIsWritten(t *testing.T) {
	r := newRig(t, "")
	free, got := make(chan bool, 1), make(chan func(), 1)
	r.onLog = func(line string) {
		if !strings.HasPrefix(line, "Static config saved by") {
			return
		}
		go func() {
			unlock, _ := fileio.StrictEditLock(r.dir+"/manager.yml", "config:local")
			got <- unlock
		}()
		select {
		case unlock := <-got:
			got <- unlock
			free <- true
		case <-time.After(100 * time.Millisecond):
			free <- false
		}
	}
	if code, _ := r.post("/api/static/config", map[string]any{"content": "api: {}"}); code != 200 {
		t.Fatalf("%d", code)
	}
	if <-free {
		t.Error("another edit could start before the save was done")
	}
	unlock := <-got
	if unlock == nil {
		t.Fatal("the lock was not free after the save")
	}
	unlock()
}

func TestAFailedWriteIsReported(t *testing.T) {
	r := newRig(t, push)
	backup, ok := r.api.Backups.BeforeWrite(r.dir + "/traefik.yml")
	if !ok {
		t.Fatal("no backup folder")
	}
	h := saver{r.api}
	r.api.Settings.Error = r.api.Settings.Info
	q := httptest.NewRequest("POST", "http://localhost/api/static/config", strings.NewReader("{}"))
	q.Header.Set("X-Api-Key", apiKey)
	var got gate.Reply
	g, err := gate.New(gate.Config{AppDir: r.dir, SecretKey: []byte("static-secret-key-0123456789abcdef01"), Getenv: func(k string) string {
		return map[string]string{"SETTINGS_PATH": r.dir + "/manager.yml"}[k]
	}, LocaleDir: viewtest.LocaleDir(t), Rates: &auth.RateStore{ConfigDir: r.dir}, Info: log.New(r, "", 0), Warn: log.New(r, "", 0), Error: log.New(r, "", 0),
		Handlers: map[string]gate.Handler{"api_static_config_save": failing{h, &save{a: r.api, target: r.dir + "/gone/traefik.yml", content: "api: {}", backup: backup}, &got}}})
	if err != nil {
		t.Fatal(err)
	}
	g.ServeHTTP(httptest.NewRecorder(), q)
	r.settle()
	if got.Status != 500 || !strings.Contains(string(got.Body), "no such file") || len(r.git.pushes) != 0 || r.read("notifications.yml") != "" {
		t.Fatalf("%d %s, pushes %v, notifications %q", got.Status, got.Body, r.git.pushes, r.read("notifications.yml"))
	}
}

type failing struct {
	saver
	st  *save
	got *gate.Reply
}

func (f failing) Decide(c *gate.Call) bool {
	c.State = f.st
	return true
}

func (f failing) Serve(c *gate.Call) gate.Reply {
	*f.got = f.saver.Serve(c)
	return *f.got
}

func TestSimultaneousSavesLeaveOneWholeFile(t *testing.T) {
	r := newRig(t, "")
	contents := map[string]bool{}
	var wg sync.WaitGroup
	for i := range 8 {
		content := fmt.Sprintf("log:\n  filePath: /%s%d", strings.Repeat("x", 20000), i)
		contents[content] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.post("/api/static/config", map[string]any{"content": content})
		}()
	}
	wg.Wait()
	if !contents[r.read("traefik.yml")] {
		t.Fatalf("%d bytes that nobody sent", len(r.read("traefik.yml")))
	}
	entries, _ := os.ReadDir(r.dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp.") {
			t.Errorf("%s left behind", e.Name())
		}
	}
}

func TestSecretsStayOutOfLogsAndNotifications(t *testing.T) {
	r := newRig(t, "")
	secret := "hmac-secret-value"
	content := "certificatesResolvers:\n  le:\n    acme:\n      email: a@b.c\n      storage: /a.json\n      eab: {kid: k, hmacEncoded: " + secret + "}\n"
	r.post("/api/static/config", map[string]any{"content": content})
	r.post("/api/static/config", map[string]any{"content": content + "x: [\n"})
	r.post("/api/static/section", map[string]any{"section": "resolvers", "action": "edit", "name": "le", "data": map[string]any{"eab_kid": "k", "eab_hmac": secret}})
	r.post("/api/static/section", map[string]any{"section": "resolvers", "action": "edit", "name": "le", "current_raw": content + "x: [", "data": map[string]any{}})
	if !strings.Contains(r.read("traefik.yml"), secret) {
		t.Fatal("not saved")
	}
	if strings.Contains(r.logs.String(), secret) || strings.Contains(r.read("notifications.yml"), secret) {
		t.Fatal("a secret is in the log or the notifications")
	}
}

func TestEditorsAreLimited(t *testing.T) {
	r := newRig(t, "")
	var held []func()
	for range editors {
		release, ok := takeSlot(context.Background())
		if !ok {
			t.Fatal("no slot")
		}
		held = append(held, release)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, ok := takeSlot(ctx); ok {
		t.Fatal("more editors than allowed")
	}
	for _, release := range held {
		release()
	}
	for range 3 * editors {
		if code, _ := r.post("/api/static/section", map[string]any{"section": "api", "action": "set", "data": map[string]any{}}); code != 200 {
			t.Fatalf("a slot was not given back: %d", code)
		}
	}
}

func TestHostileYAMLIsBounded(t *testing.T) {
	r := newRig(t, "")
	bomb := "a: &a [x,x,x,x,x,x,x,x,x]\n"
	for i := 'b'; i < 'k'; i++ {
		bomb += fmt.Sprintf("%c: &%c [*%c,*%c,*%c,*%c,*%c,*%c,*%c,*%c,*%c]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	deep := "a: " + strings.Repeat("[", 5000) + strings.Repeat("]", 5000)
	wide := "a: [" + strings.Repeat("a,", 400_000) + "a]"
	for name, src := range map[string]string{"bomb": bomb, "deep": deep, "wide": wide} {
		for _, path := range []string{"/api/static/section", "/api/static/trusted-ips/preview", "/api/static/config"} {
			start := time.Now()
			code, _ := r.post(path, map[string]any{"section": "api", "action": "set", "data": map[string]any{}, "current_raw": src, "content": src})
			if want := map[string]int{"wide": 413}[name]; code != max(want, 409) || time.Since(start) > 5*time.Second {
				t.Errorf("%s %s: %d after %v", name, path, code, time.Since(start))
			}
		}
	}
	if r.read("traefik.yml") != "log: {}\n" {
		t.Fatal("written")
	}
}
