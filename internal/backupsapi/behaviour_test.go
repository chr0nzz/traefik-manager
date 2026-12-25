package backupsapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const (
	key   = "tm_help_key_0123456789abcdef"
	stamp = ".20260101_000000.bak"
)

type rig struct {
	t    *testing.T
	dir  string
	env  map[string]string
	gate *gate.Gate
	api  *API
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

func newRig(t *testing.T, extra string, env map[string]string) *rig {
	t.Helper()
	r := &rig{t: t, dir: t.TempDir()}
	sum := sha256.Sum256([]byte(key))
	r.write("manager.yml", "setup_complete: true\nauth_enabled: true\npassword_hash: '$2b$04$UVymuUNyLo8EqbQuNqOVfOTcHlV0mmSsRgppGGOnSS08bB1kHDKBS'\n"+
		"session_epoch: 2\napi_keys:\n- {id: k1, name: help, hash: 'sha256:"+hex.EncodeToString(sum[:])+"', preview: tm_help...cdef, created_at: '2025-12-01 10:00'}\n"+extra)
	r.write("dynamic.yml", "http: {}\n")
	r.env = map[string]string{"SETTINGS_PATH": r.dir + "/manager.yml", "CONFIG_PATHS": r.dir + "/dynamic.yml", "BACKUP_DIR": r.dir + "/backups",
		"SECRET_KEY": "help-secret-key-0123456789abcdef0123", "OTP_ENCRYPTION_KEY": "H1lC2Pz1Z6vWbT1m3XqzP3w8JmJ0tO1Gq0v7m7j3m1E="}
	for k, v := range env {
		if r.env[k] = strings.ReplaceAll(v, "<CFG>", r.dir); v == "" {
			delete(r.env, k)
		}
	}
	lookup := func(k string) (string, bool) { v, ok := r.env[k]; return v, ok }
	getenv := func(k string) string { return r.env[k] }
	out := log.New(r, "", 0)
	store := &settings.Store{Path: r.dir + "/manager.yml", Env: lookup, Secrets: &auth.Secrets{ConfigDir: r.dir, Getenv: getenv}, Info: out, Warn: out}
	r.api = &API{Settings: store, Lookup: lookup, AppDir: r.dir, Reach: reach.Default(),
		Notify: &notify.Store{Path: r.dir + "/notifications.yml", Settings: store, Info: out, Warn: out},
		Agents: &routesapi.API{Settings: store, Lookup: lookup, AppDir: r.dir}, Certs: noStores}
	r.api.Git = r.api.NewRunner(gitEnviron)
	g, err := gate.New(gate.Config{AppDir: r.dir, SecretKey: []byte(r.env["SECRET_KEY"]), Getenv: getenv, LocaleDir: viewtest.LocaleDir(t),
		Handlers: r.api.Handlers(), Rates: &auth.RateStore{ConfigDir: r.dir}, Info: out, Warn: out, Error: out})
	if err != nil {
		t.Fatal(err)
	}
	r.gate = g
	return r
}

func (r *rig) write(name, body string) {
	r.t.Helper()
	p := filepath.Join(r.dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	b, err := os.ReadFile(filepath.Join(r.dir, name))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func (r *rig) do(method, path, body string) (int, map[string]any, string) {
	q := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	q.RemoteAddr = "127.0.0.1:4242"
	if body != "" {
		q.Header.Set("Content-Type", "application/json")
	}
	q.Header.Set("X-Api-Key", key)
	w := httptest.NewRecorder()
	r.gate.ServeHTTP(w, q)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Body.String()
}

func want(t *testing.T, what string, got, want any) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestListedBackupsCanBeRestoredAndDeleted(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_DIR": "<CFG>/tree", "CONFIG_PATHS": "", "STATIC_CONFIG_PATH": "<CFG>/traefik.toml"})
	r.write("tree/a+b.yml", "old: 1\n")
	r.write("tree/caf\u00e9.yml", "old: 1\n")
	r.write("traefik.toml", "old = 1\n")
	for name, target := range map[string]string{"a+b.yml": "tree/a+b.yml", "caf\u00e9.yml": "tree/caf\u00e9.yml", "traefik.toml": "traefik.toml"} {
		r.write("backups/"+name+stamp, "restored: 1\n")
		path := strings.NewReplacer("+", "%2B", "\u00e9", "%C3%A9").Replace(name + stamp)
		code, _, body := r.do("POST", "/api/restore/"+path, "")
		want(t, name+" "+body, code, 200)
		want(t, name, r.read(target), "restored: 1\n")
		code, _, body = r.do("POST", "/api/backup/delete/"+path, "")
		want(t, name+" delete "+body, code, 200)
		if _, err := os.Stat(r.dir + "/backups/" + name + stamp); err == nil {
			t.Errorf("%s is still there", name)
		}
	}
	r.write("backups/manual copy.bak", "x")
	code, _, _ := r.do("POST", "/api/restore/manual%20copy.bak", "")
	want(t, "no original name", code, 400)
	code, _, _ = r.do("POST", "/api/backup/delete/manual%20copy.bak", "")
	want(t, "delete without a stamp", code, 200)
}

func TestRestoreNeverWritesOwnFiles(t *testing.T) {
	r := newRig(t, "", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/manager.yml,<CFG>/link.yml,<CFG>/key.yml,<CFG>/program.yml,<CFG>/manager.yml.before-json-1"})
	os.Symlink(r.dir+"/manager.yml", r.dir+"/link.yml")
	os.Symlink(r.dir+"/.otp_key", r.dir+"/key.yml")
	os.Symlink(r.dir+"/program", r.dir+"/program.yml")
	r.write(".otp_key", "key")
	r.write("program", "code")
	before := r.read("manager.yml")
	r.write("manager.yml.before-json-1", before)
	for _, name := range []string{"manager.yml", "link.yml", "key.yml", "program.yml", "manager.yml.before-json-1"} {
		r.write("backups/"+name+stamp, "auth_enabled: false\n")
		code, _, body := r.do("POST", "/api/restore/"+name+stamp, "")
		want(t, name+" "+body, code, 400)
	}
	want(t, "manager.yml", r.read("manager.yml"), before)
	want(t, "the copy", r.read("manager.yml.before-json-1"), before)
	want(t, "the key", r.read(".otp_key"), "key")
	want(t, "the program", r.read("program"), "code")
}

func TestLinksInTheBackupFolderAreNotFollowed(t *testing.T) {
	r := newRig(t, "", nil)
	r.write("secret", "top secret")
	os.MkdirAll(r.dir+"/backups", 0o755)
	os.Symlink(r.dir+"/secret", r.dir+"/backups/dynamic.yml"+stamp)
	for _, p := range []string{"/api/restore/", "/api/backup/delete/"} {
		code, out, _ := r.do("POST", p+"dynamic.yml"+stamp, "")
		if code != 400 || out["error"] != "Invalid file name" {
			t.Errorf("%s: %d %v", p, code, out)
		}
	}
	want(t, "secret", r.read("secret"), "top secret")
	want(t, "config", r.read("dynamic.yml"), "http: {}\n")
}

func TestRestoreWarnsAboutUnusableYAML(t *testing.T) {
	r := newRig(t, "", nil)
	for body, warned := range map[string]bool{"http: [\n": true, "- a\n": true, "http: {}\n": false, "": false, "a: \"{{ .X }}\"\n": false} {
		r.write("backups/dynamic.yml"+stamp, body)
		code, out, _ := r.do("POST", "/api/restore/dynamic.yml"+stamp, "")
		_, has := out["warning"]
		if code != 200 || has != warned {
			t.Errorf("%q: %d %v", body, code, out)
		}
		want(t, "content", r.read("dynamic.yml"), body)
	}
	if !strings.Contains(r.read("notifications.yml"), "Invalid YAML") {
		t.Error("no notification about the broken file")
	}
}

func TestRestoreReplacesTheFileInOneStep(t *testing.T) {
	r := newRig(t, "", nil)
	r.write("backups/dynamic.yml"+stamp, "restored: 1\n")
	old, err := os.Open(r.dir + "/dynamic.yml")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	r.do("POST", "/api/restore/dynamic.yml"+stamp, "")
	b, _ := io.ReadAll(old)
	want(t, "an open reader", string(b), "http: {}\n")
	want(t, "content", r.read("dynamic.yml"), "restored: 1\n")
}

func TestRestoreWaitsForTheEditLock(t *testing.T) {
	r := newRig(t, "", nil)
	r.write("backups/dynamic.yml"+stamp, "restored: 1\n")
	unlock, ok := fileio.StrictEditLock(r.dir+"/manager.yml", "config:local")
	if !ok {
		t.Fatal("no lock")
	}
	done := make(chan int, 1)
	go func() {
		code, _, _ := r.do("POST", "/api/restore/dynamic.yml"+stamp, "")
		done <- code
	}()
	select {
	case <-done:
		t.Fatal("restored while an edit held the lock")
	case <-time.After(200 * time.Millisecond):
	}
	want(t, "content", r.read("dynamic.yml"), "http: {}\n")
	unlock()
	want(t, "status", <-done, 200)
}

func TestDanglingBackupLinkDoesNotBreakTheList(t *testing.T) {
	r := newRig(t, "", nil)
	r.write("backups/dynamic.yml"+stamp, "x")
	os.Symlink("/nonexistent", r.dir+"/backups/b.yml"+stamp)
	code, _, body := r.do("GET", "/api/backups", "")
	if code != 200 || !strings.Contains(body, "dynamic.yml") || strings.Contains(body, `"b.yml`) {
		t.Errorf("%d %s", code, body)
	}
}

func TestBackupsInOneSecondAreAllKept(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.yml")
	os.WriteFile(src, []byte("x"), 0o600)
	var wg sync.WaitGroup
	names := make(chan string, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := fileio.CreateBackupAt(src, dir+"/b", "a.yml", 0, nil, time.Now)
			if err != nil {
				t.Error(err)
			}
			names <- p
		}()
	}
	wg.Wait()
	close(names)
	seen := map[string]bool{}
	for n := range names {
		seen[n] = true
		if st, err := os.Stat(n); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", n, st, err)
		}
	}
	want(t, "different names", len(seen), 3)
}

type remote struct {
	t    *testing.T
	root string
	url  string
	down func() bool
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, append(gitEnviron(), "GIT_AUTHOR_NAME=S", "GIT_AUTHOR_EMAIL=s@example.test", "GIT_COMMITTER_NAME=S", "GIT_COMMITTER_EMAIL=s@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newRemote(t *testing.T) *remote {
	t.Helper()
	backend := filepath.Join(git(t, "/", "--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	m := &remote{t: t, root: t.TempDir()}
	git(t, "/", "init", "--quiet", "--bare", "-b", "main", m.root+"/r.git")
	git(t, m.root+"/r.git", "config", "http.receivepack", "true")
	h := &cgi.Handler{Path: backend, Env: append(gitEnviron(), "GIT_PROJECT_ROOT="+m.root, "GIT_HTTP_EXPORT_ALL=1")}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.down != nil && m.down() {
			w.WriteHeader(503)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	m.url = s.URL + "/r.git"
	return m
}

func (m *remote) tree(branch string) string {
	return git(m.t, m.root+"/r.git", "ls-tree", "-r", "--name-only", branch)
}

func TestPushDiffAndResetEndToEnd(t *testing.T) {
	m := newRemote(t)
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n",
		map[string]string{"CONFIG_DIR": "<CFG>/tree", "CONFIG_PATHS": "", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml", "ACME_JSON_PATH": "<CFG>/acme.json"})
	r.write("acme.json", "{\"le\": \"PRIVATE\"}")
	r.write("traefik.yml", "log: {}\n")
	r.write("tree/a.yml", "a: 1\r\n\n")
	r.write("tree/b.yml", "b: 1\n")
	os.Symlink(r.dir+"/acme.json", r.dir+"/tree/store.yml")
	os.Symlink(r.dir+"/manager.yml", r.dir+"/tree/own.yml")
	code, out, _ := r.do("POST", "/api/backup/git/push", `{"message": "first"}`)
	if code != 200 || out["ok"] != true {
		t.Fatalf("%d %v", code, out)
	}
	want(t, "tree", m.tree("main"), "dynamic/a.yml\ndynamic/b.yml\nstatic/traefik.yml")
	if !strings.Contains(r.logs.String(), "it is a certificate store") {
		t.Errorf("no log about the certificate store")
	}
	os.Remove(r.dir + "/tree/b.yml")
	r.api.scans.Now = func() time.Time { return time.Now().Add(time.Hour) }
	r.do("POST", "/api/backup/git/push", "")
	want(t, "deleted file", m.tree("main"), "dynamic/a.yml\nstatic/traefik.yml")
	want(t, "old commit", git(t, m.root+"/r.git", "show", "main~1:dynamic/b.yml"), "b: 1")
	_, _, body := r.do("GET", "/api/backup/git/commits", "")
	var commits []map[string]string
	json.Unmarshal([]byte(body), &commits)
	if len(commits) != 2 || commits[1]["message"] != "first" || !strings.HasPrefix(commits[0]["message"], "traefik-manager: manual at ") {
		t.Fatalf("%v", commits)
	}
	_, out, _ = r.do("GET", "/api/backup/git/commit/"+commits[0]["sha"]+"/diff", "")
	f := out["files"].([]any)[0].(map[string]any)
	if f["filename"] != "dynamic/b.yml" || f["status"] != "D" || f["old"] != "b: 1" || f["new"] != "" {
		t.Errorf("%v", out)
	}
	_, out, _ = r.do("GET", "/api/backup/git/status", "")
	want(t, "status", out["last_sha"], commits[0]["sha"][:8])
	code, _, _ = r.do("DELETE", "/api/backup/git/repo", "")
	want(t, "reset", code, 200)
	if _, err := os.Stat(r.dir + "/backups/git-repo"); err == nil {
		t.Error("the clone is still there")
	}
}

func TestUnreachableRemoteIsNotASuccess(t *testing.T) {
	m := newRemote(t)
	m.down = func() bool { return true }
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n", nil)
	for i := 0; i < 2; i++ {
		code, out, _ := r.do("POST", "/api/backup/git/push", "")
		if code != 400 || out["ok"] != false || !strings.HasPrefix(out["error"].(string), "Push failed: ") {
			t.Errorf("%d %v", code, out)
		}
	}
	if s := r.read("notifications.yml"); strings.Contains(s, "Git backup pushed") {
		t.Errorf("reported as pushed: %s", s)
	}
}

func TestUnreadableConfigStopsThePush(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	m := newRemote(t)
	r := newRig(t, "git_backup_repo: "+m.url+"\n", map[string]string{"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"})
	r.write("b.yml", "b: 1\n")
	r.do("POST", "/api/backup/git/push", "")
	os.Chmod(r.dir+"/b.yml", 0)
	code, out, _ := r.do("POST", "/api/backup/git/push", "")
	if code != 400 || !strings.HasPrefix(out["error"].(string), "Commit failed: b.yml: permission denied") {
		t.Errorf("%d %v", code, out)
	}
	want(t, "tree", m.tree("main"), "dynamic/b.yml\ndynamic/dynamic.yml")
	os.Remove(r.dir + "/b.yml")
	syscall.Mkfifo(r.dir+"/b.yml", 0o644)
	if code, _, _ = r.do("POST", "/api/backup/git/push", ""); code != 400 {
		t.Errorf("fifo: %d", code)
	}
}

func TestStoredTokenStaysWithItsRepository(t *testing.T) {
	r := newRig(t, "git_backup_repo: https://git.example.test/Owner/r.git\ngit_backup_username: bob\ngit_backup_token: STORED\n", nil)
	rec := &recorder{Git: r.api.Git}
	r.api.Git = rec
	for url, token := range map[string]string{"": "STORED", "https://GIT.example.test/Owner/r.git/": "STORED", "https://git.example.test/owner/R.git": "", "https://git.example.test:444/Owner/r.git": "",
		"http://git.example.test/Owner/r.git": "", "https://evil.test/Owner/r.git": ""} {
		r.do("POST", "/api/backup/git/test", `{"repo_url": "`+url+`"}`)
		want(t, url, rec.last.Token, token)
	}
}

type recorder struct {
	Git
	last gitbackup.Remote
}

func (r *recorder) Test(_ context.Context, rem gitbackup.Remote) error {
	r.last = rem
	return nil
}

func TestAgentPushEndToEnd(t *testing.T) {
	m := newRemote(t)
	var files, static string
	var keys []string
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		keys = append(keys, q.Header.Get("X-Api-Key"))
		if q.URL.Path == "/api/static" {
			io.WriteString(w, static)
			return
		}
		io.WriteString(w, files)
	}))
	defer agent.Close()
	r := newRig(t, "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: "+m.url+"\n", nil)
	r.write("agents.yml", "agents:\n- {id: a1, name: Edge One, url: '"+agent.URL+"', api_key: agent-key-1, git_host_backup: true}\n")
	files = `{"files": [{"name": "a.yml", "content": "a: 1\n"}, {"name": "b.yml", "content": "b"}, {"name": "acme.json", "content": "{}"}, {"name": "..", "content": "x"}, {"name": ".git", "content": "x"}, {"name": ".gitattributes", "content": "* working-tree-encoding=x"}, {"name": ".gitmodules", "content": "x"}, {"name": "run.sh", "content": "x"}, {"name": "notes.txt", "content": "x"}]}`
	static = `{"content": "log: {}\n"}`
	code, out, _ := r.do("POST", "/api/backup/git/push?agent_id=a1", "")
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	want(t, "tree", m.tree("edge-one"), "dynamic/a.yml\ndynamic/b.yml\nstatic/traefik.yml")
	want(t, "key", keys[0], "agent-key-1")
	for _, name := range []string{".gitattributes", ".gitmodules", "run.sh", "notes.txt", "acme.json"} {
		if !strings.Contains(r.logs.String(), "Not pushing '"+name+"' from the agent") {
			t.Errorf("%s was left out without a log line", name)
		}
	}
	files = `{"files": [{"name": "a.yml", "content": "a: 3\n"}], "unreadable": [{"name": "b.yml", "code": "file_unreadable"}, {"name": "../x.yml"}, {}]}`
	r.api.AutoPushAgent("a1", "route save")
	r.api.WaitForPushes(context.Background())
	want(t, "unreadable on the agent", m.tree("edge-one"), "dynamic/a.yml\ndynamic/b.yml\nstatic/traefik.yml")
	files = `{"files": [{"name": "a.yml", "content": "a: 2\n"}]}`
	r.api.AutoPushAgent("a1", "route save")
	if !r.api.WaitForPushes(context.Background()) {
		t.Fatal("not done")
	}
	want(t, "deleted on the agent", m.tree("edge-one"), "dynamic/a.yml\nstatic/traefik.yml")
	asked := len(keys)
	r.write("agents.yml", strings.Replace(r.read("agents.yml"), "git_host_backup: true", "git_host_backup: false", 1))
	r.api.AutoPushAgent("a1", "route save")
	r.api.WaitForPushes(context.Background())
	want(t, "requests for an agent that does not use the host repository", len(keys), asked)
	r.write("agents.yml", strings.Replace(r.read("agents.yml"), "git_host_backup: false", "git_host_backup: true", 1))
	files = `{"files": []}`
	r.api.AutoPushAgent("a1", "route save")
	r.api.WaitForPushes(context.Background())
	want(t, "an agent without files", m.tree("edge-one"), "dynamic/a.yml\nstatic/traefik.yml")
	if s := r.read("notifications.yml"); !strings.Contains(s, "Git backup pushed (Edge One: route save)") {
		t.Errorf("%s", s)
	}
	code, out, _ = r.do("DELETE", "/api/backup/git/repo?agent_id=a1", "")
	want(t, "reset", code, 200)
}

func TestAgentStaticFileIsPushedOnlyUnderAConfigName(t *testing.T) {
	for path, tree := range map[string]string{
		"/etc/traefik/main.toml":      "dynamic/a.yml\nstatic/main.toml",
		" /etc/traefik/main.YAML ":    "dynamic/a.yml\nstatic/main.YAML",
		"/etc/traefik/.gitattributes": "dynamic/a.yml",
		"/etc/traefik/acme.json":      "dynamic/a.yml",
		"/etc/traefik/run.sh":         "dynamic/a.yml",
	} {
		m := newRemote(t)
		agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
			if q.URL.Path == "/api/static" {
				io.WriteString(w, `{"content": "log: {}\n"}`)
				return
			}
			io.WriteString(w, `{"files": [{"name": "a.yml", "content": "a: 1\n"}]}`)
		}))
		r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: "+m.url+"\n", nil)
		r.write("agents.yml", "agents:\n- {id: a1, name: edge, url: '"+agent.URL+"', api_key: k, static_config_path: '"+path+"'}\n")
		code, out, _ := r.do("POST", "/api/backup/git/push?agent_id=a1", "")
		agent.Close()
		if code != 200 {
			t.Fatalf("%d %v", code, out)
		}
		want(t, path, m.tree("edge"), tree)
	}
}

func TestAutoPush(t *testing.T) {
	m := newRemote(t)
	for extra, pushed := range map[string]bool{"git_backup_enabled: true\n": true, "git_backup_enabled: false\n": false, "git_backup_enabled: true\ngit_backup_auto_push: false\n": false} {
		r := newRig(t, extra+"git_backup_repo: "+m.url+"\n", nil)
		r.api.AutoPush("route save")
		r.api.AutoPushAgent("nope", "route save")
		r.api.WaitForPushes(context.Background())
		got := strings.Contains(r.read("notifications.yml"), "Git backup pushed (route save)")
		if got != pushed {
			t.Errorf("%q: pushed %v", extra, got)
		}
		git(t, m.root+"/r.git", "for-each-ref", "--format=delete %(refname)")
		os.RemoveAll(m.root + "/r.git/refs/heads/main")
	}
	r := newRig(t, "git_backup_enabled: true\ngit_backup_repo: http://169.254.169.254/r\n", nil)
	r.api.AutoPush("route save")
	r.api.WaitForPushes(context.Background())
	if s := r.read("notifications.yml"); !strings.Contains(s, "Git backup failed (route save): Repo init failed: Target address not allowed") {
		t.Errorf("%s", s)
	}
}

func TestAMaskedRepositoryWithoutASchemeIsTheStoredOne(t *testing.T) {
	r := newRig(t, "git_backup_repo: 'u:REPOSECRET@git.test/r.git'\n", nil)
	code, _, body := r.do("POST", "/api/backup/git/test", `{"repo_url": "***@git.test/r.git"}`)
	if strings.Contains(body, "Type the full URL") || strings.Contains(body, "REPOSECRET") {
		t.Errorf("unchanged: %d %s", code, body)
	}
	if code, _, body = r.do("POST", "/api/backup/git/test", `{"repo_url": "***@git.test/other.git"}`); code != 400 || !strings.Contains(body, "Type the full URL") {
		t.Errorf("edited: %d %s", code, body)
	}
}
