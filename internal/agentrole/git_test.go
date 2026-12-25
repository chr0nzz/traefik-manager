package agentrole

import (
	"fmt"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

type gitServer struct {
	t    *testing.T
	root string
	http *httptest.Server

	mu   sync.Mutex
	seen []string
	hold func(w http.ResponseWriter, r *http.Request) bool
}

func plainGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C",
		"GIT_AUTHOR_NAME=Someone", "GIT_AUTHOR_EMAIL=someone@example.test", "GIT_COMMITTER_NAME=Someone", "GIT_COMMITTER_EMAIL=someone@example.test"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitHost(t *testing.T) *gitServer {
	t.Helper()
	backend := filepath.Join(plainGit(t, t.TempDir(), "--exec-path"), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	s := &gitServer{t: t, root: t.TempDir()}
	plainGit(t, s.root, "init", "--quiet", "--bare", "-b", "main", "r.git")
	plainGit(t, s.bare(), "config", "http.receivepack", "true")
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + s.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	s.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.Method+" "+r.Host+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		hold := s.hold
		s.mu.Unlock()
		if hold == nil || !hold(w, r) {
			h.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(s.http.Close)
	return s
}

func (s *gitServer) bare() string { return filepath.Join(s.root, "r.git") }

func (s *gitServer) url() string { return s.http.URL + "/r.git" }

func (s *gitServer) when(hold func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = hold
}

func (s *gitServer) requests() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.seen, "\n")
}

func (s *gitServer) files(rev string) string {
	return plainGit(s.t, s.bare(), "ls-tree", "-r", "--format=%(objectmode) %(path)", rev)
}

func (s *gitServer) content(path string) string {
	return plainGit(s.t, s.bare(), "show", "main:"+path)
}

func (s *gitServer) count() string { return plainGit(s.t, s.bare(), "rev-list", "--count", "main") }

func (s *gitServer) env(more ...string) []string {
	out := append([]string{}, more...)
	for _, kv := range []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_BACKUP_ENABLED=1", "GIT_BACKUP_REPO=" + s.url(), "GIT_BACKUP_AUTO_PUSH=0"} {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.ContainsFunc(more, func(m string) bool { return strings.HasPrefix(m, name+"=") }) {
			out = append(out, kv)
		}
	}
	return out
}

func (s *gitServer) commit(files map[string]string) string {
	s.t.Helper()
	dir := s.t.TempDir()
	plainGit(s.t, dir, "clone", "--quiet", s.bare(), ".")
	plainGit(s.t, dir, "checkout", "--quiet", "-B", "main")
	for name, text := range files {
		writeTo(s.t, filepath.Join(dir, name), text)
	}
	plainGit(s.t, dir, "add", "-A", "-f")
	plainGit(s.t, dir, "commit", "--quiet", "--allow-empty", "-m", "by someone")
	plainGit(s.t, dir, "push", "--quiet", "origin", "main")
	return plainGit(s.t, dir, "rev-parse", "HEAD")
}

func writeTo(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return absent
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (a *inside) pushed(want string) string {
	w := a.ask("POST", "/api/backup/git/push", "", mainKey)
	if body := strings.TrimSpace(w.Body.String()); w.Code != 200 || want != "" && body != want {
		return fmt.Sprintf("push: %d %s", w.Code, body)
	}
	return ""
}

func (a *inside) mustPush(t *testing.T) {
	t.Helper()
	if problem := a.pushed(`{"ok":true}`); problem != "" {
		t.Fatal(problem)
	}
}

func TestTheCloneWorksInBothDirections(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	extra := s.env("TMA_API_KEY=" + mainKey)
	file := filepath.Join(dir, "config", "a.yml")
	for i, which := range []string{"v1", "v2", "v1", "v2"} {
		writeTo(t, file, fmt.Sprintf("n: %d\n", i))
		writeTo(t, filepath.Join(dir, "config", "b.yml"), "b: 1\n")
		if i == 1 {
			os.Remove(filepath.Join(dir, "config", "b.yml"))
		}
		r := start(t, which, dir, extra...)
		if got := r.main("POST", "/api/backup/git/push", ""); got.status != 200 {
			t.Fatalf("%d %s: %d %s\n%s", i, which, got.status, got.body, r.out)
		}
		if got := s.count(); got != fmt.Sprint(i+1) {
			t.Fatalf("after %s: %s commits, want %d", which, got, i+1)
		}
		if got := s.content("dynamic/a.yml"); got != fmt.Sprintf("n: %d", i) {
			t.Errorf("after %s: %q", which, got)
		}
		if has := strings.Contains(s.files("main"), "dynamic/b.yml"); has == (i == 1) {
			t.Errorf("after %s: %s", which, s.files("main"))
		}
		if got := r.main("GET", "/api/backup/git/commits", ""); strings.Count(got.body, `"sha"`) != i+1 {
			t.Errorf("%s shows %s", which, got.body)
		}
		if got := plainGit(t, filepath.Join(dir, "backups", "git-repo"), "fsck", "--no-dangling"); strings.Contains(got, "error") {
			t.Errorf("after %s: %s", which, got)
		}
		r.stop()
	}
}

func TestFilesTheAgentCannotReadKeepTheirLastVersion(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	conf := filepath.Join(dir, "config")
	a := within(t, dir, s.env("STATIC_CONFIG_PATH="+filepath.Join(dir, "static", "traefik.yml"))...)
	for _, name := range []string{"a.yml", "pipe.yml", "away.toml"} {
		writeTo(t, filepath.Join(conf, name), "first: 1\n")
	}
	writeTo(t, filepath.Join(dir, "static", "traefik.yml"), "s: 1\n")
	a.mustPush(t)
	for _, name := range []string{"pipe.yml", "away.toml"} {
		os.Remove(filepath.Join(conf, name))
	}
	os.Remove(filepath.Join(dir, "static", "traefik.yml"))
	if err := syscall.Mkfifo(filepath.Join(conf, "pipe.yml"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeTo(t, filepath.Join(dir, "secret.pem"), "private")
	os.Symlink(filepath.Join(dir, "secret.pem"), filepath.Join(conf, "away.toml"))
	os.Symlink(filepath.Join(dir, "secret.pem"), filepath.Join(dir, "static", "traefik.yml"))
	writeTo(t, filepath.Join(conf, "a.yml"), "second: 1\n")
	w := a.ask("POST", "/api/backup/git/push", "", mainKey)
	for _, name := range []string{"pipe.yml", "away.toml", "traefik.yml"} {
		if !strings.Contains(w.Body.String(), `"name":"`+name+`"`) || !strings.Contains(a.out.String(), name) {
			t.Errorf("%s is not named: %d %s\n%s", name, w.Code, w.Body, a.out)
		}
	}
	for path, want := range map[string]string{"dynamic/a.yml": "second: 1", "dynamic/pipe.yml": "first: 1", "dynamic/away.toml": "first: 1", "static/traefik.yml": "s: 1"} {
		if got := s.content(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestStoresAndOwnFilesStayOutOfTheBackup(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	conf := filepath.Join(dir, "config")
	acme := []string{filepath.Join(conf, "store.yml"), filepath.Join(dir, "acme", "named.yml"), filepath.Join(dir, "acme", "linked.yml")}
	a := within(t, dir, s.env("ACME_JSON_PATH="+strings.Join(acme, ","))...)
	for _, path := range append(acme, filepath.Join(conf, "named.yml"), filepath.Join(dir, "backups", "backups", "old.yml")) {
		writeTo(t, path, "private: 1\n")
	}
	os.Symlink(acme[2], filepath.Join(conf, "link.yml"))
	os.Symlink(filepath.Join(dir, "backups", "backups", "old.yml"), filepath.Join(conf, "own.yml"))
	for _, name := range []string{"a.yml", "b.YAML", "c.toml"} {
		writeTo(t, filepath.Join(conf, name), "a: 1\n")
	}
	for _, name := range []string{"notes.txt", "acme.json", ".env", "key.pem", "a.yml.bak"} {
		writeTo(t, filepath.Join(conf, name), "private: 1\n")
	}
	a.mustPush(t)
	if got, want := s.files("main"), "100644 dynamic/a.yml\n100644 dynamic/b.YAML\n100644 dynamic/c.toml"; got != want {
		t.Errorf("pushed\n%s", got)
	}
	sha := s.commit(map[string]string{"dynamic/store.yml": "x: 1\n", "dynamic/named.yml": "x: 1\n", "dynamic/link.yml": "x: 1\n", "dynamic/own.yml": "x: 1\n", "dynamic/a.yml": "a: 2\n",
		"dynamic/notes.txt": "x", "dynamic/acme.json": "{}", "dynamic/sub/a.yml": "x: 1\n", "a.yml": "x: 1\n"})
	a.mustPush(t)
	w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey)
	if want := `"skipped":["link.yml","named.yml","own.yml","store.yml"]`; w.Code != 200 || !strings.Contains(w.Body.String(), want) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if got := gitText(t, filepath.Join(conf, "a.yml")); got != "a: 2\n" {
		t.Errorf("a.yml: %q", got)
	}
	for _, path := range append(acme, filepath.Join(conf, "named.yml"), filepath.Join(conf, "acme.json"), filepath.Join(conf, "notes.txt"), filepath.Join(dir, "backups", "backups", "old.yml")) {
		if got := gitText(t, path); got != "private: 1\n" {
			t.Errorf("%s was changed: %q", path, got)
		}
	}
}

func TestARestoreWritesOnlyWhatDiffers(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	conf := filepath.Join(dir, "config")
	a := within(t, dir, s.env()...)
	writeTo(t, filepath.Join(conf, "same.yml"), "same: 1\n")
	writeTo(t, filepath.Join(conf, "other.yml"), "old: 1\r\n\r\n")
	a.mustPush(t)
	sha := plainGit(t, s.bare(), "rev-parse", "main")
	writeTo(t, filepath.Join(conf, "other.yml"), "new: 1\n")
	before, _ := os.Stat(filepath.Join(conf, "same.yml"))
	if w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey); strings.TrimSpace(w.Body.String()) != `{"ok":true,"restored":2}` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	after, _ := os.Stat(filepath.Join(conf, "same.yml"))
	if !after.ModTime().Equal(before.ModTime()) || !os.SameFile(before, after) {
		t.Error("the equal file was written")
	}
	if got := gitText(t, filepath.Join(conf, "other.yml")); got != "old: 1\r\n\r\n" {
		t.Errorf("other.yml: %q", got)
	}
	saved, _ := filepath.Glob(filepath.Join(dir, "backups", "backups", "*.bak"))
	if len(saved) != 1 || !strings.Contains(saved[0], "other.yml.") || gitText(t, saved[0]) != "new: 1\n" {
		t.Errorf("backups: %v", saved)
	}
}

func TestARestoreChangesNothingWhenOneFileCannotBeSaved(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	conf := filepath.Join(dir, "config")
	a := within(t, dir, s.env()...)
	writeTo(t, filepath.Join(conf, "a.yml"), "a: 1\n")
	writeTo(t, filepath.Join(conf, "z.yml"), "z: 1\n")
	a.mustPush(t)
	sha := plainGit(t, s.bare(), "rev-parse", "main")
	writeTo(t, filepath.Join(conf, "a.yml"), "a: 2\n")
	os.Remove(filepath.Join(conf, "z.yml"))
	syscall.Mkfifo(filepath.Join(conf, "z.yml"), 0o644)
	w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey)
	if w.Code != 500 || codeOf(w) != "backup_failed_nothing_restored" || !strings.Contains(w.Body.String(), "z.yml") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if got := gitText(t, filepath.Join(conf, "a.yml")); got != "a: 2\n" {
		t.Errorf("a.yml: %q", got)
	}
	if _, items := a.events.since(0); items != 1 {
		t.Errorf("%d events", items)
	}
}

func TestAFileChangedDuringARestoreIsSavedToo(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir)
	path := filepath.Join(dir, "config", "a.yml")
	writeTo(t, path, "between: 1\n")
	if err := a.git.(*git).save(restored{path: path, data: []byte("new: 1\n"), was: &fileio.Content{Data: []byte("old: 1\n")}}); err != nil {
		t.Fatal(err)
	}
	saved, _ := filepath.Glob(filepath.Join(dir, "backups", "backups", "a.yml.*.bak"))
	if len(saved) != 1 || gitText(t, saved[0]) != "between: 1\n" || gitText(t, path) != "new: 1\n" {
		t.Errorf("backups %v, file %q", saved, gitText(t, path))
	}
}

func TestARestoreOfAnAgentWithOneFile(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	file := filepath.Join(dir, "one", "routes.yml")
	writeTo(t, file, "r: 1\n")
	writeTo(t, filepath.Join(dir, "one", "other.yml"), "mine: 1\n")
	sha := s.commit(map[string]string{"dynamic/routes.yml": "r: 0\n", "dynamic/other.yml": "o: 0\n", "routes.yml": "top: 1\n", "static/traefik.yml": "s: 1\n"})
	a := within(t, dir, s.env()...)
	a.cfg.ConfigPath = file
	a.mustPush(t)
	if got := s.files("main"); strings.Contains(got, "one") || s.content("dynamic/other.yml") != "o: 0" {
		t.Errorf("pushed\n%s", got)
	}
	os.Remove(file)
	for range 2 {
		if w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey); strings.TrimSpace(w.Body.String()) != `{"ok":true,"restored":1}` {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if gitText(t, file) != "r: 0\n" || gitText(t, filepath.Join(dir, "one", "other.yml")) != "mine: 1\n" || gitText(t, filepath.Join(dir, "one", "traefik.yml")) != absent {
			t.Error("another file was written, or the own one was not")
		}
		writeTo(t, file, "r: 5\n")
	}
	a.cfg.ConfigPath = filepath.Join(dir, "one", "routes.conf")
	writeTo(t, a.cfg.ConfigPath, "x")
	if w := a.ask("POST", "/api/backup/git/push", "", mainKey); !strings.Contains(w.Body.String(), "routes.conf: it is not a .yml, .yaml or .toml file") || strings.Contains(s.files("main"), "conf") {
		t.Errorf("%s\n%s", w.Body, s.files("main"))
	}
}

func TestAnAgentWithoutConfigFilesGetsAllOfThemBack(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	sha := s.commit(map[string]string{"dynamic/a.yml": "a: 1\n", "dynamic/b.toml": "b = 1\n", "dynamic/c.yml": " \n"})
	a := within(t, dir, s.env()...)
	a.mustPush(t)
	w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey)
	if !strings.Contains(w.Body.String(), `"restored":2,"skipped":["c.yml"]`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if gitText(t, filepath.Join(dir, "config", "a.yml")) != "a: 1\n" || gitText(t, filepath.Join(dir, "config", "b.toml")) != "b = 1\n" || gitText(t, filepath.Join(dir, "config", "c.yml")) != absent {
		t.Error("not every file came back, or the empty one did")
	}
}

func TestSavesAtTheSameTimeEndWithTheLastContent(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	a := within(t, dir, s.env("GIT_BACKUP_AUTO_PUSH=1")...)
	var active, most int
	var mu sync.Mutex
	s.when(func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/git-receive-pack") || r.Method != "POST" {
			return false
		}
		mu.Lock()
		active++
		most = max(most, active)
		mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		return false
	})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if w := a.ask("POST", "/api/configs", fmt.Sprintf(`{"name":"f%d.yml","content":"n: %d\n"}`, i, i), mainKey); w.Code != 200 {
				t.Errorf("%d %s", w.Code, w.Body)
			}
		})
	}
	wg.Wait()
	eventually(t, "the last file", func() bool {
		return exec.Command("git", "-C", s.bare(), "cat-file", "-e", "main").Run() == nil && strings.Count(s.files("main"), "dynamic/f") == 8
	})
	if most != 1 {
		t.Errorf("%d pushes at the same time", most)
	}
	if _, n := a.events.since(0); n != 0 {
		t.Errorf("%s", a.out)
	}
}

func TestAPushIsOnlyReportedWhenTheRemoteHasIt(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	a := within(t, dir, s.env()...)
	writeTo(t, filepath.Join(dir, "config", "a.yml"), "a: 1\n")
	s.when(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.Contains(r.URL.RequestURI(), "receive-pack") {
			w.WriteHeader(403)
			return true
		}
		return false
	})
	for range 2 {
		if w := a.ask("POST", "/api/backup/git/push", "", mainKey); w.Code != 500 || !strings.Contains(w.Body.String(), "push failed: ") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	s.when(nil)
	a.mustPush(t)
	if got := s.content("dynamic/a.yml"); got != "a: 1" {
		t.Errorf("%q", got)
	}
}

func TestTheStoredTokenStaysWithItsRepository(t *testing.T) {
	s, other := gitHost(t), gitHost(t)
	refuse := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "" {
			return false
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(401)
		return true
	}
	s.when(refuse)
	other.when(refuse)
	a := within(t, t.TempDir(), s.env("GIT_BACKUP_USERNAME=me", "GIT_BACKUP_TOKEN=stored-secret")...)
	try := func(body string) int { return a.ask("POST", "/api/backup/git/test", body, mainKey).Code }
	if code := try(""); code != 200 {
		t.Errorf("the stored address: %d", code)
	}
	for _, address := range []string{other.url(), strings.ToUpper(s.url()[:4]) + s.url()[4:] + "x", s.http.URL + "/R.git"} {
		if code := try(`{"repo_url":"` + address + `"}`); code != 400 {
			t.Errorf("%s: %d", address, code)
		}
	}
	for _, line := range strings.Split(s.requests()+"\n"+other.requests(), "\n") {
		if strings.Contains(line, "Basic") && !strings.Contains(line, "/r.git/") || strings.Contains(line, "Basic") && strings.Contains(line, other.http.Listener.Addr().String()) {
			t.Errorf("sent to %s", line)
		}
	}
	if code := try(`{"repo_url":"` + other.url() + `","token":"new"}`); code != 200 {
		t.Errorf("a new token for a new address: %d", code)
	}
}

func TestSecretsInAGitAddressAreHidden(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	s.when(func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(500); return true })
	address := strings.Replace(s.url(), "http://", "http://someone:hidden%2Fword@", 1)
	a := within(t, dir, s.env("GIT_BACKUP_TOKEN=stored-secret", "GIT_BACKUP_REPO="+address, "GIT_BACKUP_AUTO_PUSH=1")...)
	writeTo(t, filepath.Join(dir, "config", "a.yml"), "a: 1\n")
	shown := a.ask("POST", "/api/backup/git/test", "", mainKey).Body.String() + a.ask("POST", "/api/backup/git/push", "", mainKey).Body.String()
	a.ask("POST", "/api/configs", `{"name":"a.yml","content":"a: 2\n"}`, mainKey)
	eventually(t, "the event", func() bool { _, n := a.events.since(0); return n == 1 })
	shown += a.ask("GET", "/api/events", "", mainKey).Body.String() + a.out.String()
	if !strings.Contains(shown, "auto-push failed: push failed: ") {
		t.Errorf("%s", shown)
	}
	for _, secret := range []string{"hidden", "word@", "stored-secret"} {
		if strings.Contains(shown, secret) {
			t.Errorf("%s is shown:\n%s", secret, shown)
		}
	}
}

func TestGitGetsTheVariablesOfTheAgentWithoutItsSecrets(t *testing.T) {
	dir := t.TempDir()
	ssh, out := filepath.Join(dir, "ssh.sh"), filepath.Join(dir, "seen")
	os.WriteFile(ssh, []byte("#!/bin/sh\n{ echo \"args $*\"; env; } >> '"+out+"'\nexit 1\n"), 0o755)
	for _, name := range []string{"GIT_SSH_COMMAND", "GIT_SSH"} {
		os.Remove(out)
		a := within(t, dir, "PATH="+os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_BACKUP_REPO=ssh://git@127.0.0.1:2222/r.git", "GIT_BACKUP_TOKEN=token-secret",
			"CROWDSEC_API_KEY=cs-secret", "TRAEFIK_API_PASSWORD=pw-secret", "HTTPS_PROXY=http://proxy.test:1", "NO_PROXY=x.test", name+"="+ssh)
		if w := a.ask("POST", "/api/backup/git/test", "", mainKey); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
		seen := gitText(t, out)
		for _, want := range []string{"-o HostName=127.0.0.1", "-p 2222", "HTTPS_PROXY=http://proxy.test:1", "NO_PROXY=x.test"} {
			if !strings.Contains(seen, want) {
				t.Errorf("%s: %q is missing in\n%s", name, want, seen)
			}
		}
		for _, secret := range []string{mainKey, "cs-secret", "pw-secret"} {
			if strings.Contains(seen, secret) {
				t.Errorf("%s: git sees %s", name, secret)
			}
		}
	}
}

func TestAPushGoesThroughTheProxyOfTheAgent(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	writeTo(t, filepath.Join(dir, "config", "a.yml"), "a: 1\n")
	push := func(more ...string) *httptest.ResponseRecorder {
		a := within(t, dir, append(s.env("http_proxy="+s.http.URL), more...)...)
		a.cfg.GitBackupRepo = "http://git.backup.invalid/r.git"
		return a.ask("POST", "/api/backup/git/push", "", mainKey)
	}
	if w := push("NO_PROXY=.backup.invalid"); w.Code != 500 || !strings.Contains(w.Body.String(), "target address not allowed") || s.requests() != "" {
		t.Errorf("NO_PROXY: %d %s\n%s", w.Code, w.Body, s.requests())
	}
	if w := push(); w.Code != 200 || !strings.Contains(s.requests(), "git.backup.invalid") {
		t.Errorf("%d %s\n%s", w.Code, w.Body, s.requests())
	}
}

func (r *running) saveAndWait(arrived chan struct{}) {
	r.t.Helper()
	got := r.main("POST", "/api/configs", `{"name":"a.yml","content":"a: 1\n"}`)
	select {
	case <-arrived:
	case <-time.After(20 * time.Second):
		r.t.Fatalf("no push reached the server: %d %s\n%s\n%s", got.status, got.body, r.main("GET", "/api/events", "").body, r.out)
	}
}

func TestStopWaitsForARunningPush(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	r := start(t, "v2", dir, s.env("GIT_BACKUP_AUTO_PUSH=1")...)
	arrived := make(chan struct{}, 10)
	s.when(func(w http.ResponseWriter, q *http.Request) bool {
		arrived <- struct{}{}
		time.Sleep(300 * time.Millisecond)
		return false
	})
	r.saveAndWait(arrived)
	began := time.Now()
	r.stop()
	if r.code != 0 || !strings.Contains(r.out.String(), "git backup pushed") {
		t.Fatalf("exit code %d after %v\n%s", r.code, time.Since(began), r.out)
	}
	if got := s.content("dynamic/a.yml"); got != "a: 1" {
		t.Errorf("%q", got)
	}
}

func TestStopDoesNotWaitForeverForAPush(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	r := start(t, "v2", dir, s.env("GIT_BACKUP_AUTO_PUSH=1")...)
	arrived, gone := make(chan struct{}, 10), make(chan struct{})
	defer close(gone)
	s.when(func(w http.ResponseWriter, q *http.Request) bool {
		arrived <- struct{}{}
		<-gone
		return true
	})
	r.saveAndWait(arrived)
	began := time.Now()
	r.stop()
	if took := time.Since(began); took < stopTime-time.Second || took > stopTime+2*time.Second || r.code != 0 {
		t.Errorf("%v, exit code %d", took, r.code)
	}
}

func TestABranchNameGitRefusesIsAnError(t *testing.T) {
	s := gitHost(t)
	a := within(t, t.TempDir(), s.env("GIT_BACKUP_BRANCH=a:refs/heads/main")...)
	if w := a.ask("POST", "/api/backup/git/push", "", mainKey); w.Code != 500 || !strings.Contains(w.Body.String(), "branch name") || s.requests() != "" {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAnEmptyAgentStillRefusesStoresAndOtherFiles(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	conf := filepath.Join(dir, "conf.yml")
	static, single := filepath.Join(dir, "static", "traefik.conf"), filepath.Join(conf, "acme.yml")
	os.MkdirAll(conf, 0o755)
	writeTo(t, filepath.Join(dir, "acme", "acme.yml"), "private: 1\n")
	sha := s.commit(map[string]string{"dynamic/acme.yml": "x: 1\n", "dynamic/conf.yml": "x: 2\n", "static/traefik.conf": "x: 1\n", "dynamic/none.yml": "\n"})
	a := within(t, dir, s.env("ACME_JSON_PATH="+filepath.Join(dir, "acme", "acme.yml"), "STATIC_CONFIG_PATH="+static)...)
	a.cfg.ConfigPath = conf
	a.pushed("")
	restore := func(want string) {
		t.Helper()
		if w := a.ask("POST", "/api/backup/git/restore/"+sha, "", mainKey); !strings.Contains(w.Body.String(), want) {
			t.Errorf("%d %s, want %s", w.Code, w.Body, want)
		}
		if gitText(t, static) != absent || gitText(t, single) != absent {
			t.Error("a store or another kind of file was written")
		}
	}
	restore(`"restored":1,"skipped":["acme.yml","none.yml"]`)
	if got := gitText(t, filepath.Join(conf, "conf.yml")); got != "x: 2\n" {
		t.Errorf("conf.yml: %q", got)
	}
	a.cfg.ConfigPath = single
	restore(`"code":"commit_no_configs"`)
	a.cfg.ConfigPath = filepath.Join(conf, "none.yml")
	restore(`"skipped":["none.yml"]`)
}

func TestLargeDiffsSayThatTheyWereCut(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	s.commit(map[string]string{"README.md": "x"})
	many := map[string]string{}
	for i := range 310 {
		many[fmt.Sprintf("dynamic/f%d.yml", i)] = "a: 1\n"
	}
	sha := s.commit(many)
	a := within(t, dir, s.env()...)
	a.mustPush(t)
	if w := a.ask("GET", "/api/backup/git/commit/"+sha+"/diff", "", mainKey); !strings.Contains(w.Body.String(), `"truncated":true`) || strings.Count(w.Body.String(), `"filename"`) != 300 {
		t.Errorf("%d %.300s", w.Code, w.Body)
	}
}

func TestAPushReadsNoFileDuringASave(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	a := within(t, dir, s.env()...)
	path := filepath.Join(dir, "config", "a.yml")
	writeTo(t, path, "half: 1\n")
	a.files.Lock()
	locked := true
	defer func() {
		if locked {
			a.files.Unlock()
		}
	}()
	done := make(chan string, 1)
	go func() { done <- a.pushed("") }()
	eventually(t, "the fetch", func() bool { return s.requests() != "" })
	select {
	case <-done:
		t.Fatal("the push did not wait for the save")
	case <-time.After(300 * time.Millisecond):
	}
	writeTo(t, path, "whole: 1\n")
	a.files.Unlock()
	locked = false
	if problem := <-done; problem != "" || s.content("dynamic/a.yml") != "whole: 1" {
		t.Errorf("%s %s", problem, s.content("dynamic/a.yml"))
	}
}

func TestTheEndOfTheAgentStopsGit(t *testing.T) {
	s, dir := gitHost(t), t.TempDir()
	a := within(t, dir, s.env()...)
	writeTo(t, filepath.Join(dir, "config", "a.yml"), "a: 1\n")
	arrived, gone := make(chan struct{}, 10), make(chan struct{})
	defer close(gone)
	s.when(func(w http.ResponseWriter, r *http.Request) bool {
		arrived <- struct{}{}
		<-gone
		return true
	})
	done := make(chan struct{})
	go func() { a.pushed(""); close(done) }()
	<-arrived
	a.cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("git still runs")
	}
}
