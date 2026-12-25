package gitbackup

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type server struct {
	t     *testing.T
	root  string
	http  *httptest.Server
	mu    sync.Mutex
	auth  []string
	paths []string
	user  string
	pass  string
	wrap  func(w http.ResponseWriter, r *http.Request, next http.Handler)
}

func cleanGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(testEnv(t, nil)(), "GIT_AUTHOR_NAME=Someone", "GIT_AUTHOR_EMAIL=someone@example.test",
		"GIT_COMMITTER_NAME=Someone", "GIT_COMMITTER_EMAIL=someone@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return string(out)
}

func newServer(t *testing.T) *server {
	t.Helper()
	execPath := strings.TrimSpace(cleanGit(t, "/", "--exec-path"))
	backend := filepath.Join(execPath, "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git-http-backend is not installed")
	}
	s := &server{t: t, root: t.TempDir()}
	cleanGit(t, "/", "init", "--quiet", "--bare", "-b", "main", s.root+"/r.git")
	cleanGit(t, s.root+"/r.git", "config", "http.receivepack", "true")
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + s.root, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	s.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.paths = append(s.paths, r.URL.Path)
		wrap, user, pass := s.wrap, s.user, s.pass
		s.mu.Unlock()
		if user != "" {
			u, p, _ := r.BasicAuth()
			if u != user || p != pass {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(401)
				return
			}
		}
		if wrap != nil {
			wrap(w, r, h)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(s.http.Close)
	return s
}

func (s *server) protect(user, pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user, s.pass = user, pass
}

func (s *server) intercept(f func(w http.ResponseWriter, r *http.Request, next http.Handler)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wrap = f
}

func (s *server) seen() (paths, auth []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...), append([]string(nil), s.auth...)
}

func (s *server) url() string { return s.http.URL + "/r.git" }

func (s *server) show(rev string) string { return cleanGit(s.t, s.root+"/r.git", "show", rev) }

func (s *server) list(branch string) string {
	return strings.TrimSpace(cleanGit(s.t, s.root+"/r.git", "ls-tree", "-r", "--format=%(objectmode) %(path)", branch))
}

func (s *server) count(branch string) string {
	return strings.TrimSpace(cleanGit(s.t, s.root+"/r.git", "rev-list", "--count", branch))
}

func (s *server) commit(branch string, change func(dir string)) {
	s.t.Helper()
	dir := s.t.TempDir()
	cleanGit(s.t, dir, "clone", "--quiet", s.root+"/r.git", ".")
	if strings.TrimSpace(cleanGit(s.t, dir, "branch", "-r", "--list", "origin/"+branch)) != "" {
		cleanGit(s.t, dir, "checkout", "--quiet", "-B", branch, "origin/"+branch)
	} else {
		cleanGit(s.t, dir, "checkout", "--quiet", "-B", branch)
	}
	change(dir)
	cleanGit(s.t, dir, "add", "-A", "-f")
	cleanGit(s.t, dir, "commit", "--quiet", "--allow-empty", "-m", "by someone")
	cleanGit(s.t, dir, "push", "--quiet", "origin", branch)
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRunner(t *testing.T) *Runner {
	t.Helper()
	return &Runner{BackupDir: filepath.Join(t.TempDir(), "backups"), Author: Host, Environ: testEnv(t, nil)}
}

func files(pairs ...string) Change {
	var set FileSet
	for i := 0; i+1 < len(pairs); i += 2 {
		set.Files = append(set.Files, File{Path: pairs[i], Data: []byte(pairs[i+1])})
	}
	return Change{Message: "test push", Files: func(context.Context) (FileSet, error) { return set, nil }}
}

func mustPush(t *testing.T, r *Runner, rem Remote, ch Change) bool {
	t.Helper()
	out := r.Push(context.Background(), HostRepo, rem, ch)
	if out.Err != nil {
		t.Fatalf("push: %v", out.Err)
	}
	return out.Changed
}

func pushError(t *testing.T, r *Runner, rem Remote, ch Change) *Failure {
	t.Helper()
	out := r.Push(context.Background(), HostRepo, rem, ch)
	var f *Failure
	if !errors.As(out.Err, &f) {
		t.Fatalf("got %+v, want a failure", out)
	}
	return f
}

func same(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

func TestPushWritesExactBytesAndHistory(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	body := "http:\r\n  a: 1\n\n\xff\n"
	if !mustPush(t, r, rem, files("dynamic/a.yml", body, "static/traefik.yml", "log: {}\n")) {
		t.Error("the first push reported no change")
	}
	same(t, "blob", s.show("main:dynamic/a.yml"), body)
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml\n100644 static/traefik.yml")
	same(t, "author", strings.TrimSpace(cleanGit(t, s.root+"/r.git", "log", "-1", "--format=%an <%ae> %cn %s", "main")), "Traefik Manager <traefik-manager@localhost> Traefik Manager test push")
	if mustPush(t, r, rem, files("dynamic/a.yml", body, "static/traefik.yml", "log: {}\n")) {
		t.Error("a push without changes reported one")
	}
	same(t, "commits", s.count("main"), "1")
	mustPush(t, r, rem, files("dynamic/a.yml", "x\n", "static/traefik.yml", "log: {}\n"))
	same(t, "commits", s.count("main"), "2")
	c := r.Commits(context.Background(), HostRepo)
	if len(c) != 2 || c[0].Subject != "test push" {
		t.Errorf("commits %+v", c)
	}
	d := r.Diff(context.Background(), HostRepo, c[0].SHA)
	if len(d.Files) != 1 || d.Files[0].Name != "dynamic/a.yml" || d.Files[0].Status != "M" || d.Files[0].New != "x" || d.Files[0].Old != "http:\n  a: 1\n\n\uFFFD" {
		t.Errorf("diff %+v", d)
	}
}

func TestPushKeepsWorkOfOthersAndTheirHistory(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "1"))
	s.commit("main", func(d string) {
		put(t, d, "README.md", "hello")
		put(t, d, "dynamic/theirs.yml", "theirs")
		put(t, d, "dynamic/a.yml", "edited")
	})
	mustPush(t, r, rem, files("dynamic/a.yml", "2"))
	same(t, "tree", s.list("main"), "100644 README.md\n100644 dynamic/a.yml\n100644 dynamic/theirs.yml")
	same(t, "commits", s.count("main"), "3")
	same(t, "content", s.show("main:dynamic/a.yml"), "2")
}

func TestPushRetriesWhenTheRemoteMoves(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "1"))
	var once sync.Once
	s.intercept(func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if req.URL.RawQuery == "service=git-receive-pack" {
			once.Do(func() { s.commit("main", func(d string) { put(t, d, "README.md", "race") }) })
		}
		next.ServeHTTP(w, req)
	})
	mustPush(t, r, rem, files("dynamic/a.yml", "2"))
	same(t, "tree", s.list("main"), "100644 README.md\n100644 dynamic/a.yml")
	same(t, "commits", s.count("main"), "3")
}

func TestPushRemovesOnlyFilesItPutThere(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "a", "dynamic/b.yml", "b", "dynamic/c.yml", "c", "dynamic/k.yml", "k", "static/traefik.yml", "s"))
	s.commit("main", func(d string) {
		put(t, d, "dynamic/theirs.yml", "theirs")
		put(t, d, "dynamic/c.yml", "now theirs")
		put(t, d, "notes.txt", "n")
	})
	ch := files("dynamic/a.yml", "a")
	inner := ch.Files
	ch.Files = func(ctx context.Context) (FileSet, error) {
		set, err := inner(ctx)
		set.Keep = []string{"dynamic/k.yml"}
		return set, err
	}
	if !mustPush(t, r, rem, ch) {
		t.Error("no change")
	}
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml\n100644 dynamic/c.yml\n100644 dynamic/k.yml\n100644 dynamic/theirs.yml\n100644 notes.txt\n100644 static/traefik.yml")
	same(t, "old commit", s.show("main~2:dynamic/b.yml"), "b")
}

func TestPushRemovesNothingFromAnotherInstall(t *testing.T) {
	s, one, two := newServer(t), newRunner(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, one, rem, files("dynamic/one.yml", "1"))
	mustPush(t, two, rem, files("dynamic/two.yml", "2"))
	mustPush(t, one, rem, files("dynamic/one.yml", "1b"))
	same(t, "tree", s.list("main"), "100644 dynamic/one.yml\n100644 dynamic/two.yml")
	one.Reset(context.Background(), HostRepo)
	mustPush(t, one, rem, files("dynamic/new.yml", "1c"))
	same(t, "after a new clone", s.list("main"), "100644 dynamic/new.yml\n100644 dynamic/one.yml\n100644 dynamic/two.yml")
}

func TestPushRemovesNothingWhenNoConfigFileIsLeft(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "a", "dynamic/b.yml", "b"))
	if mustPush(t, r, rem, files()) {
		t.Error("changed")
	}
	mustPush(t, r, rem, files("static/traefik.yml", "s"))
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml\n100644 dynamic/b.yml\n100644 static/traefik.yml")
}

func TestPushRemovesFilesOfAV1Clone(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	dir := r.Dir(HostRepo)
	os.MkdirAll(dir, 0o755)
	cleanGit(t, dir, "init", "--quiet", "-b", "main")
	cleanGit(t, dir, "remote", "add", "origin", s.url())
	put(t, dir, "dynamic/a.yml", "a")
	put(t, dir, "dynamic/gone.yml", "g")
	cleanGit(t, dir, "add", "-A")
	cleanGit(t, dir, "-c", "user.name=x", "commit", "--quiet", "-m", "v1", "--author", "Traefik Manager <traefik-manager@localhost>")
	cleanGit(t, dir, "push", "--quiet", "origin", "HEAD:main")
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "a"))
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml")
	if st, err := os.Stat(filepath.Join(dir, ".git", "config")); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("config of the v1 clone: %v %v", st, err)
	}
	cleanGit(t, dir, "fetch", "--quiet", "origin", "main")
	cleanGit(t, dir, "reset", "--quiet", "--hard", "FETCH_HEAD")
	if _, err := os.Stat(filepath.Join(dir, "dynamic", "gone.yml")); err == nil {
		t.Error("the v1 working tree still has the removed file")
	}
}

func TestLinksFromTheRemoteAreNeverFollowed(t *testing.T) {
	for name, link := range map[string][]string{
		"config file": {"dynamic/a.yml"}, "static file": {"static/traefik.yml"}, "dynamic folder": {"dynamic"},
		"static folder": {"static"}, "sub folder": {"dynamic/one"}, "both": {"dynamic", "static"},
	} {
		for _, inside := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				s, r := newServer(t), newRunner(t)
				outside := t.TempDir()
				put(t, outside, "keep.yml", "keep")
				s.commit("main", func(d string) {
					for _, l := range link {
						target := outside
						if strings.HasSuffix(l, ".yml") {
							target = outside + "/keep.yml"
						}
						if inside {
							target = "../.git/config"
						}
						os.MkdirAll(filepath.Dir(filepath.Join(d, l)), 0o755)
						if err := os.Symlink(target, filepath.Join(d, l)); err != nil {
							t.Fatal(err)
						}
					}
				})
				mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A", "dynamic/one/r.yml", "R", "static/traefik.yml", "S"))
				same(t, "tree", s.list("main"), "100644 dynamic/a.yml\n100644 dynamic/one/r.yml\n100644 static/traefik.yml")
				entries, _ := os.ReadDir(outside)
				b, _ := os.ReadFile(outside + "/keep.yml")
				if len(entries) != 1 || string(b) != "keep" {
					t.Errorf("outside the clone: %v %q", entries, b)
				}
				entries, _ = os.ReadDir(r.Dir(HostRepo))
				if len(entries) != 1 || entries[0].Name() != ".git" {
					t.Errorf("files of the remote were written to disk: %v", entries)
				}
			})
		}
	}
}

func TestNamesTakenByOthersAreReported(t *testing.T) {
	for taken, want := range map[string]string{
		"dynamic":            "dynamic is a file in the backup repository, not a folder",
		"dynamic/a.yml/kept": "dynamic/a.yml is a folder in the backup repository, not a file",
	} {
		s, r := newServer(t), newRunner(t)
		s.commit("main", func(d string) { put(t, d, taken, "kept") })
		f := pushError(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
		if f.Step != StepCommit || f.Detail != want {
			t.Errorf("%s: %+v", taken, f)
		}
		same(t, taken, s.show("main:"+taken), "kept")
	}
}

func TestGitignoreOfTheRepositoryIsRespected(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	s.commit("main", func(d string) {
		put(t, d, ".gitignore", "secret.yml\n")
		put(t, d, "dynamic/.gitignore", "*.local.yml\n")
		put(t, d, "dynamic/kept.local.yml", "old")
	})
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A", "dynamic/secret.yml", "S", "dynamic/x.local.yml", "X", "dynamic/kept.local.yml", "new"))
	same(t, "tree", s.list("main"), "100644 .gitignore\n100644 dynamic/.gitignore\n100644 dynamic/a.yml\n100644 dynamic/kept.local.yml")
	same(t, "tracked file", s.show("main:dynamic/kept.local.yml"), "new")
}

func TestOddNamesAreSkipped(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A", "dynamic/..", "x", "dynamic/../up.yml", "x", "dynamic/.git/config", "x",
		"dynamic/.GIT", "x", "../x", "x", "other/x.yml", "x", "dynamic/", "x", "dynamic//b", "x", "dynamic/caf\u00e9 \"1\".yml", "ok", "dynamic/a\nb.yml", "ok"))
	same(t, "tree", s.list("main"), "100644 \"dynamic/a\\nb.yml\"\n100644 dynamic/a.yml\n100644 \"dynamic/caf\\303\\251 \\\"1\\\".yml\"")
}

func TestFileModes(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	yes, no := true, false
	set := FileSet{Files: []File{{Path: "dynamic/x.yml", Data: []byte("1"), Exec: &yes}, {Path: "dynamic/y.yml", Data: []byte("1"), Exec: &no}, {Path: "dynamic/z.yml", Data: []byte("1")}}}
	ch := Change{Message: "m", Files: func(context.Context) (FileSet, error) { return set, nil }}
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, ch)
	same(t, "tree", s.list("main"), "100755 dynamic/x.yml\n100644 dynamic/y.yml\n100644 dynamic/z.yml")
	set.Files[0].Exec, set.Files[1].Exec = nil, &yes
	mustPush(t, r, rem, ch)
	same(t, "tree", s.list("main"), "100755 dynamic/x.yml\n100755 dynamic/y.yml\n100644 dynamic/z.yml")
}

func TestUnreachableRemoteIsReportedAndSentLater(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	var down atomic.Bool
	down.Store(true)
	s.intercept(func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if down.Load() {
			w.WriteHeader(502)
			return
		}
		next.ServeHTTP(w, req)
	})
	for i := 0; i < 3; i++ {
		if f := pushError(t, r, rem, files("dynamic/a.yml", "A")); f.Step != StepPush || !strings.Contains(f.Detail, "502") {
			t.Fatalf("push %d: %+v", i, f)
		}
	}
	if n := len(r.Commits(context.Background(), HostRepo)); n != 1 {
		t.Errorf("%d local commits, want 1", n)
	}
	down.Store(false)
	if !mustPush(t, r, rem, files("dynamic/a.yml", "A")) {
		t.Error("the waiting commit was not reported as pushed")
	}
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml")
	same(t, "commits", s.count("main"), "1")
}

func TestTokenGoesOnlyToTheRepository(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	s.protect("bob", "SECRET+tok")
	rem := Remote{URL: s.url(), Branch: "main", Username: "bob", Token: "SECRET+tok"}
	mustPush(t, r, rem, files("dynamic/a.yml", "A"))
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("bob:SECRET+tok"))
	if _, sent := s.seen(); !strings.Contains(strings.Join(sent, "\n"), want) {
		t.Error("the token was not used")
	}
	filepath.WalkDir(r.BackupDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "SECRET") {
				t.Errorf("%s holds the token", p)
			}
		}
		return nil
	})
	rem.Token = "WRONG-tok"
	f := pushError(t, r, rem, files("dynamic/a.yml", "B"))
	if f.Step != StepPush || strings.Contains(f.Detail, "WRONG") {
		t.Errorf("%+v", f)
	}
	other := newServer(t)
	other.protect("x", "y")
	s.intercept(func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		http.Redirect(w, req, other.http.URL+req.URL.RequestURI(), http.StatusFound)
	})
	rem.Token = "SECRET+tok"
	pushError(t, r, rem, files("dynamic/a.yml", "C"))
	if paths, _ := other.seen(); len(paths) != 0 {
		t.Errorf("a redirect was followed: %v", paths)
	}
}

func TestUserInfoIsHiddenInErrors(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	s.protect("bob", "right")
	u, _ := url.Parse(s.url())
	rem := Remote{URL: "http://bob:hunter2pw@" + u.Host + "/r.git", Branch: "main"}
	f := pushError(t, r, rem, files("dynamic/a.yml", "A"))
	err := r.Test(context.Background(), rem)
	if err == nil || strings.Contains(err.Error()+f.Detail, "hunter2pw") {
		t.Errorf("%+v %v", f, err)
	}
	st, serr := os.Stat(filepath.Join(r.Dir(HostRepo), ".git", "config"))
	if serr != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the clone config that holds the URL is %v", st.Mode())
	}
}

func TestRefusedAddressesNeverReachGit(t *testing.T) {
	bin := t.TempDir()
	marker := filepath.Join(bin, "ran")
	put(t, bin, "git", "#!/bin/sh\ncase \"$*\" in *config*) exit 1;; esac\necho \"$*\" >> "+marker+"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r := newRunner(t)
	r.Resolver = fakeDNS{"meta.example.test": {"169.254.169.254"}, "mixed.example.test": {"203.0.113.5", "169.254.169.254"}}
	for _, u := range []string{"http://169.254.169.254/r", "http://meta.example.test/r", "http://mixed.example.test/r", "ssh://203.0.113.5#@169.254.169.254/r",
		"git://meta.example.test/r", "ssh://git@meta.example.test/r", "http://missing.example.test/r", "https://a@b@203.0.113.5/r", "http://[fe80::1]/r",
		"ssh://git@[2001:db8::1%a;b]/r", "ssh://git@[2001:db8::1%a$b]:2222/r", "ssh://git@[2001:db8::1%3]/r", "https://[2001:db8::1%eth0]/r", "git://[2001:db8::1%eth0]/r"} {
		if f := pushError(t, r, Remote{URL: u}, files("dynamic/a.yml", "A")); f.Reason != BadAddress {
			t.Errorf("%s: %+v", u, f)
		}
		var f *Failure
		if !errors.As(r.Test(context.Background(), Remote{URL: u}), &f) || f.Reason != BadAddress {
			t.Errorf("%s: test %+v", u, f)
		}
	}
	for _, u := range []string{"file:///etc", "ext::sh -c id", "/tmp/r", "", "fd::7", "-x"} {
		if f := pushError(t, r, Remote{URL: u}, files("dynamic/a.yml", "A")); f.Reason != BadScheme {
			t.Errorf("%s: %+v", u, f)
		}
		var f *Failure
		if !errors.As(r.Test(context.Background(), Remote{URL: u}), &f) || f.Reason != BadScheme {
			t.Errorf("%s: test %+v", u, f)
		}
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("git ran: %s", b)
	}
}

func TestGitConnectsToTheCheckedAddress(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	_, port, _ := strings.Cut(strings.TrimPrefix(s.http.URL, "http://"), ":")
	r.Resolver = fakeDNS{"pinned.example.invalid": {"127.0.0.1"}}
	mustPush(t, r, Remote{URL: "http://pinned.example.invalid:" + port + "/r.git", Branch: "main"}, files("dynamic/a.yml", "A"))
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml")
}

func TestUnresolvableHostGoesThroughTheProxy(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	r.Resolver = fakeDNS{}
	r.Environ = testEnv(t, map[string]string{"http_proxy": s.http.URL})
	mustPush(t, r, Remote{URL: "http://behind-proxy.example.invalid/r.git", Branch: "main"}, files("dynamic/a.yml", "A"))
	same(t, "tree", s.list("main"), "100644 dynamic/a.yml")
}

func TestHungRemoteTimesOutAndStopsGit(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	r.Timeout = 700 * time.Millisecond
	release := make(chan struct{})
	defer close(release)
	s.intercept(func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		select {
		case <-release:
		case <-req.Context().Done():
		}
	})
	began := time.Now()
	f := pushError(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
	if f.Reason != TimedOut || time.Since(began) > 10*time.Second {
		t.Errorf("%+v after %s", f, time.Since(began))
	}
	var tf *Failure
	if !errors.As(r.Test(context.Background(), Remote{URL: s.url()}), &tf) || tf.Reason != TimedOut {
		t.Errorf("test: %+v", tf)
	}
	time.Sleep(200 * time.Millisecond)
	out, _ := exec.Command("pgrep", "-af", s.url()).Output()
	if strings.Contains(string(out), "remote-http") {
		t.Errorf("still running: %s", out)
	}
}

func TestBrokenCloneIsMadeAgain(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	rem := Remote{URL: s.url(), Branch: "main"}
	mustPush(t, r, rem, files("dynamic/a.yml", "A"))
	os.RemoveAll(filepath.Join(r.Dir(HostRepo), ".git", "objects"))
	os.Remove(filepath.Join(r.Dir(HostRepo), ".git", "HEAD"))
	mustPush(t, r, rem, files("dynamic/a.yml", "B"))
	same(t, "content", s.show("main:dynamic/a.yml"), "B")
}

func TestARepositoryAroundTheBackupFolderIsNotTouched(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	around := filepath.Dir(r.BackupDir)
	cleanGit(t, around, "init", "--quiet", "-b", "main")
	put(t, around, "home.txt", "mine")
	cleanGit(t, around, "add", "home.txt")
	cleanGit(t, around, "commit", "--quiet", "-m", "home")
	os.MkdirAll(filepath.Join(r.Dir(HostRepo), ".git"), 0o755)
	if c := r.Commits(context.Background(), HostRepo); len(c) != 0 {
		t.Errorf("read commits of the repository around it: %+v", c)
	}
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
	same(t, "around", strings.TrimSpace(cleanGit(t, around, "log", "--format=%s")), "home")
	if _, err := os.Stat(filepath.Join(around, "home.txt")); err != nil {
		t.Error(err)
	}
}

func TestSwitchingBranchesWithTheSamePrefix(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	for _, b := range []string{"a", "main", "a/b"} {
		if b == "a/b" {
			cleanGit(t, s.root+"/r.git", "update-ref", "-d", "refs/heads/a")
		}
		mustPush(t, r, Remote{URL: s.url(), Branch: b}, files("dynamic/a.yml", b))
		same(t, b, s.show(b+":dynamic/a.yml"), b)
	}
}

func TestPushWaitsForTheV1Lock(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	os.MkdirAll(r.BackupDir, 0o755)
	f, err := os.Create(filepath.Join(r.BackupDir, ".git-push.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan Outcome, 1)
	go func() {
		done <- r.Push(context.Background(), HostRepo, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "A"))
	}()
	reset := make(chan error, 1)
	os.MkdirAll(r.Dir(HostRepo), 0o755)
	go func() { reset <- r.Reset(context.Background(), HostRepo) }()
	select {
	case out := <-done:
		t.Fatalf("pushed while v1 held the lock: %+v", out)
	case <-reset:
		t.Fatal("reset while v1 held the lock")
	case <-time.After(300 * time.Millisecond):
	}
	if asked, _ := s.seen(); len(asked) != 0 {
		t.Error("the remote was contacted while v1 held the lock")
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if out := <-done; out.Err != nil {
		t.Fatal(out.Err)
	}
	if err := <-reset; err != nil {
		t.Fatal(err)
	}
}

func TestLockWaitEndsWithTheContext(t *testing.T) {
	r := newRunner(t)
	unlock, err := r.lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if _, err := r.lock(ctx); !errors.Is(err, ErrBusy) {
		t.Fatalf("got %v", err)
	}
}

func TestResetStaysInTheBackupFolder(t *testing.T) {
	r := newRunner(t)
	outside := t.TempDir()
	put(t, outside, "keep", "x")
	put(t, r.BackupDir, "dynamic.yml.20260101_000000.bak", "x")
	for _, name := range []string{"", ".", "..", "../x", "git-agent-", "git-agent-../..", "git-agent-a/b", "dynamic.yml.20260101_000000.bak", "git-repo/.."} {
		if err := r.Reset(context.Background(), name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
	os.Symlink(outside, r.Dir(HostRepo))
	if err := r.Reset(context.Background(), HostRepo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Error("reset followed a link")
	}
	if _, err := os.Lstat(r.Dir(HostRepo)); err == nil {
		t.Error("the link is still there")
	}
	put(t, r.Dir(AgentRepo("a1")), "x", "x")
	if err := r.Reset(context.Background(), AgentRepo("a1")); err != nil || r.Exists(AgentRepo("a1")) {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(r.BackupDir, "dynamic.yml.20260101_000000.bak")); err != nil {
		t.Error(err)
	}
}

func TestDiffLimits(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	big := strings.Repeat("x", maxDiffSide+1)
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "a"))
	s.commit("main", func(d string) {
		put(t, d, "big.txt", big)
		put(t, d, "small.txt", "s")
		put(t, d, "dynamic/caf\u00e9 \"q\"\n.yml", "odd")
		os.Symlink("/etc/passwd", filepath.Join(d, "link"))
	})
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "a"))
	sha := r.Commits(context.Background(), HostRepo)[0].SHA
	d := r.Diff(context.Background(), HostRepo, sha)
	got := map[string]string{}
	for _, f := range d.Files {
		got[f.Name] = f.New
	}
	if !d.Cut || got["big.txt"] != "" || got["small.txt"] != "s" || got["link"] != "/etc/passwd" || got["dynamic/caf\u00e9 \"q\"\n.yml"] != "odd" {
		t.Errorf("cut %v files %q", d.Cut, got)
	}
	s.commit("main", func(d string) {
		for i := 0; i <= maxDiffFiles; i++ {
			put(t, d, "many/"+strconv.Itoa(i), "x")
		}
	})
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, files("dynamic/a.yml", "a"))
	d = r.Diff(context.Background(), HostRepo, r.Commits(context.Background(), HostRepo)[0].SHA)
	if len(d.Files) != maxDiffFiles || !d.Cut {
		t.Errorf("%d files, cut %v", len(d.Files), d.Cut)
	}
	for _, bad := range []string{"HEAD", "", "--output=/tmp/x", "abcdef", "ABCDEF12", "0123abcd\n", "0123abcd..x"} {
		if ValidSHA(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestAskpassHelperIsNotReplacedThroughALink(t *testing.T) {
	r := newRunner(t)
	outside := filepath.Join(t.TempDir(), "x.sh")
	os.WriteFile(outside, []byte(askpassScript), 0o700)
	os.MkdirAll(r.BackupDir, 0o755)
	os.Symlink(outside, filepath.Join(r.BackupDir, ".git-askpass.sh"))
	f, err := r.askpass()
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	p := filepath.Join(r.BackupDir, ".git-askpass.sh")
	st, _ := os.Lstat(p)
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0o700 {
		t.Errorf("%v", st.Mode())
	}
	os.WriteFile(p, []byte("#!/bin/sh\necho \"$GIT_ASKPASS_PASS\"\n"), 0o700)
	if f, err = r.askpass(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if b, _ := os.ReadFile(p); string(b) != askpassScript {
		t.Error("a changed helper was kept")
	}
}

func TestAskpassAnswersOnlyTheRepository(t *testing.T) {
	r := newRunner(t)
	for _, c := range [][3]string{
		{"https://git.example.test/r.git", "Username for 'https://git.example.test': ", "repo-user"},
		{"https://git.example.test/r.git", "Password for 'https://git.example.test': ", "REPO-TOKEN"},
		{"https://git.example.test/r.git", "Password for 'https://repo-user@git.example.test': ", "REPO-TOKEN"},
		{"https://Git.Example.TEST:8443/r.git", "Password for 'https://Git.Example.TEST:8443': ", "REPO-TOKEN"},
		{"https://git.example.test/r.git", "Password for 'http://puser@proxy.example.test:3128': ", ""},
		{"https://git.example.test/r.git", "Password for 'https://git.example.test.evil.test': ", ""},
		{"https://git.example.test/r.git", "Password for 'http://git.example.test': ", ""},
		{"https://git.example.test:8443/r.git", "Password for 'https://git.example.test': ", ""},
		{"https://git.example.test/r.git", "Enter passphrase for key '/root/.ssh/id_ed25519': ", ""},
	} {
		env, files, done := r.commandEnv(call{remote: &Remote{URL: c[0], Username: "repo-user", Token: "REPO-TOKEN"}})
		cmd := exec.Command("sh", "-c", `exec "$GIT_ASKPASS" "$1"`, "sh", c[1])
		cmd.Env, cmd.ExtraFiles = env, files
		out, err := cmd.Output()
		done()
		if err != nil {
			t.Fatal(err)
		}
		same(t, c[1], string(out), c[2])
	}
}

func TestSurroundingEnvironmentCannotSteerGit(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	trap := t.TempDir()
	cleanGit(t, trap, "init", "--quiet", "-b", "main")
	hooks := t.TempDir()
	marker := filepath.Join(hooks, "ran")
	for _, h := range []string{"pre-push", "reference-transaction", "post-commit", "pre-commit"} {
		put(t, hooks, h, "#!/bin/sh\ntouch "+marker+"\n")
		os.Chmod(filepath.Join(hooks, h), 0o755)
	}
	r.Environ = testEnv(t, map[string]string{"@config": "[core]\n\thooksPath = " + hooks + "\n[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = /bin/false\n",
		"GIT_DIR": trap + "/.git", "GIT_WORK_TREE": trap, "GIT_INDEX_FILE": trap + "/idx", "GIT_OBJECT_DIRECTORY": trap + "/objects", "GIT_NAMESPACE": "trap", "GIT_TRACE": "1", "GIT_TRACE_CURL": "1", "GIT_ASKPASS": "/bin/false"})
	s.protect("u", "TOKEN-x")
	mustPush(t, r, Remote{URL: s.url(), Branch: "main", Username: "u", Token: "TOKEN-x"}, files("dynamic/a.yml", "A"))
	if _, err := os.Stat(marker); err == nil {
		t.Error("a hook ran")
	}
	if _, err := os.Stat(trap + "/idx"); err == nil {
		t.Error("GIT_INDEX_FILE was used")
	}
	if _, err := os.Stat(trap + "/objects"); err == nil {
		t.Error("GIT_OBJECT_DIRECTORY was used")
	}
	f := pushError(t, r, Remote{URL: s.url(), Branch: "main", Username: "u", Token: "bad"}, files("dynamic/a.yml", "B"))
	if strings.Contains(f.Detail, "trace") || strings.Contains(f.Detail, "Info:") {
		t.Errorf("trace output in the error: %s", f.Detail)
	}
}

func TestSecretsGitPrintsAreHidden(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	real := filepath.Join(strings.TrimSpace(cleanGit(t, "/", "--exec-path")), "git")
	if _, err := os.Stat(real); err != nil {
		t.Skip("no git in its exec path")
	}
	bin := t.TempDir()
	put(t, bin, "git", "#!/bin/sh\nfor a in \"$@\"; do case \"$a\" in push|ls-remote) echo \"fatal: $GIT_ASKPASS_PASS $URLPASS\" >&2; exit 1;; esac; done\nexec "+real+" \"$@\"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	r.Environ = testEnv(t, map[string]string{"URLPASS": "url-secret"})
	u, _ := url.Parse(s.url())
	rem := Remote{URL: "http://bob:url-secret@" + u.Host + "/r.git", Branch: "main", Token: "token-secret"}
	same(t, "push", pushError(t, r, rem, files("dynamic/a.yml", "A")).Detail, "fatal: *** ***")
	var f *Failure
	if !errors.As(r.Test(context.Background(), rem), &f) {
		t.Fatal("no failure")
	}
	same(t, "test", f.Detail, "fatal: *** ***")
}

func TestSafePath(t *testing.T) {
	for _, p := range []string{"dynamic/.git", "dynamic/.Git/x", "dynamic/git~1", "dynamic", "x/a", "dynamic/./a", "static/../a", "/dynamic/a", "dynamic/a\x00"} {
		if SafePath(p) {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"dynamic/a.yml", "static/traefik.yml", "dynamic/.gitx/a", "dynamic/one/a b.yml"} {
		if !SafePath(p) {
			t.Errorf("%q refused", p)
		}
	}
}

func TestMessageIsCleaned(t *testing.T) {
	for in, want := range map[string]string{"\n\n a  \n\n\n\nb\t\n\n": " a\n\nb", "x\x00y": "xy", "# not a comment": "# not a comment", " \n ": "", "a\xffb": "a\uFFFDb"} {
		same(t, in, cleanMessage(in), want)
	}
	s, r := newServer(t), newRunner(t)
	ch := files("dynamic/a.yml", "A")
	ch.Message = " \n"
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, ch)
	same(t, "default message", r.Commits(context.Background(), HostRepo)[0].Subject, "traefik-manager: backup")
}

func TestLeftOutFilesAreReported(t *testing.T) {
	s, r := newServer(t), newRunner(t)
	s.commit("main", func(d string) { put(t, d, ".gitignore", "secret.yml\n") })
	left := map[string]LeftOut{}
	ch := files("dynamic/a.yml", "A", "dynamic/secret.yml", "S", "dynamic/.git", "x")
	change := Change{Message: "m", Files: func(ctx context.Context) (FileSet, error) {
		set, err := ch.Files(ctx)
		set.Left = func(path string, why LeftOut) { left[path] = why }
		return set, err
	}}
	mustPush(t, r, Remote{URL: s.url(), Branch: "main"}, change)
	if len(left) != 2 || left["dynamic/secret.yml"] != LeftIgnored || left["dynamic/.git"] != LeftName {
		t.Errorf("%v", left)
	}
}
