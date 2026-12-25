package agentcorpus

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type gitRemote struct {
	set    *Remote
	dir    string
	bare   string
	config string
	addr   string
	srv    *http.Server
	mu     sync.Mutex
	seen   map[string]bool
	seeded []string
}

func (g *gitRemote) git(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + g.config, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C", "TZ=UTC", "GIT_DEFAULT_HASH=sha1"}, env...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, errs.String())
	}
	return strings.TrimRight(out.String(), "\n"), nil
}

const gitConfig = "[init]\n\tdefaultBranch = main\n[user]\n\tuseConfigOnly = true\n[gc]\n\tauto = 0\n[maintenance]\n\tauto = false\n[advice]\n\tdefaultBranchName = false\n"

func newRemote(set *Remote, dir string) (*gitRemote, error) {
	g := &gitRemote{set: set, dir: dir, bare: filepath.Join(dir, "repo.git"), config: filepath.Join(dir, "gitconfig"), seen: map[string]bool{}}
	return g, os.WriteFile(g.config, []byte(gitConfig), 0o600)
}

func startRemote(set *Remote, dir string) (*gitRemote, error) {
	g, err := newRemote(set, dir)
	if err != nil {
		return nil, err
	}
	if _, err := g.git(dir, nil, "init", "--quiet", "--bare", g.bare); err != nil {
		return nil, err
	}
	if _, err := g.git(g.bare, nil, "config", "http.receivepack", "true"); err != nil {
		return nil, err
	}
	branch := set.Branch
	if branch == "" {
		branch = "main"
	}
	if len(set.Commits) > 0 {
		work := filepath.Join(dir, "seed")
		if _, err := g.git(dir, nil, "init", "--quiet", work); err != nil {
			return nil, err
		}
		for i, c := range set.Commits {
			if err := os.RemoveAll(filepath.Join(work, "x")); err != nil {
				return nil, err
			}
			listed, err := g.git(work, nil, "ls-files")
			if err != nil {
				return nil, err
			}
			for _, name := range strings.Fields(listed) {
				os.Remove(filepath.Join(work, name))
			}
			for name, content := range c.Files {
				path := filepath.Join(work, name)
				os.MkdirAll(filepath.Dir(path), 0o755)
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					return nil, err
				}
			}
			for name, target := range c.Links {
				path := filepath.Join(work, name)
				os.MkdirAll(filepath.Dir(path), 0o755)
				if err := os.Symlink(target, path); err != nil {
					return nil, err
				}
			}
			when := fmt.Sprintf("2025-03-0%d 10:00:00 +0000", i+1)
			who := []string{"GIT_AUTHOR_NAME=Someone", "GIT_AUTHOR_EMAIL=someone@example.test", "GIT_COMMITTER_NAME=Someone", "GIT_COMMITTER_EMAIL=someone@example.test",
				"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when}
			if _, err := g.git(work, nil, "add", "-A"); err != nil {
				return nil, err
			}
			if _, err := g.git(work, who, "commit", "--quiet", "--allow-empty", "-m", c.Message); err != nil {
				return nil, err
			}
			sha, err := g.git(work, nil, "rev-parse", "HEAD")
			if err != nil {
				return nil, err
			}
			g.seeded = append(g.seeded, sha)
		}
		if _, err := g.git(work, nil, "push", "--quiet", g.bare, "HEAD:refs/heads/"+branch); err != nil {
			return nil, err
		}
		if _, err := g.git(g.bare, nil, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g.addr = ln.Addr().String()
	g.srv = &http.Server{Handler: g, ErrorLog: log.New(io.Discard, "", 0)}
	go g.srv.Serve(ln)
	return g, nil
}

func (g *gitRemote) url() string { return "http://" + g.addr + "/repo.git" }

func (g *gitRemote) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, signed := r.BasicAuth()
	line := "git " + r.Method + " " + r.URL.RequestURI()
	if signed {
		line += " | " + user + ":" + pass
	}
	g.mu.Lock()
	g.seen[line] = true
	g.mu.Unlock()
	if rest, ok := strings.CutPrefix(r.URL.Path, "/moved"); ok && g.set.Moved {
		r.URL.Path = rest
	} else if g.set.Moved {
		http.Redirect(w, r, "/moved"+r.URL.RequestURI(), http.StatusFound)
		return
	}
	switch {
	case g.set.Status != 0:
		w.WriteHeader(g.set.Status)
		return
	case g.set.Token != "" && (pass != g.set.Token || user != g.set.User):
		w.Header().Set("WWW-Authenticate", `Basic realm="corpus"`)
		w.WriteHeader(http.StatusUnauthorized)
		return
	case g.set.ReadOnly && strings.Contains(r.URL.RequestURI(), "receive-pack"):
		w.WriteHeader(http.StatusForbidden)
		return
	}
	exe, err := g.git(g.dir, nil, "--exec-path")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	h := &cgi.Handler{Path: filepath.Join(exe, "git-http-backend"), Dir: g.dir, Stderr: io.Discard, Logger: log.New(io.Discard, "", 0),
		Env: []string{"GIT_PROJECT_ROOT=" + g.dir, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=" + g.config, "GIT_CONFIG_NOSYSTEM=1", "PATH=" + os.Getenv("PATH")}}
	h.ServeHTTP(w, r)
}

func (g *gitRemote) take() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := sorted(g.seen)
	g.seen = map[string]bool{}
	return out
}

func (g *gitRemote) heads() string {
	out, err := g.git(g.bare, nil, "for-each-ref", "--format=%(refname) %(objectname)")
	if err != nil {
		return ""
	}
	return out
}

func (g *gitRemote) clone(target string) error {
	if _, err := g.git(g.dir, nil, "clone", "--quiet", g.bare, target); err != nil {
		return err
	}
	_, err := g.git(target, nil, "remote", "set-url", "origin", g.url())
	return err
}

func (g *gitRemote) names(clone string) map[string]string {
	out := map[string]string{}
	for _, dir := range []string{g.bare, clone} {
		if _, err := os.Stat(dir); err != nil {
			continue
		}
		listed, err := g.git(dir, nil, "rev-list", "--all", "--topo-order", "--reverse")
		if err != nil {
			continue
		}
		for _, sha := range strings.Fields(listed) {
			if out[sha] == "" {
				out[sha] = fmt.Sprintf("<commit %d>", len(out)+1)
			}
		}
	}
	return out
}

func (g *gitRemote) history() (map[string][]string, error) {
	out := map[string][]string{}
	heads := g.heads()
	if g.set == nil || heads == "" {
		return out, nil
	}
	for _, line := range strings.Split(heads, "\n") {
		ref, _, _ := strings.Cut(line, " ")
		listed, err := g.git(g.bare, nil, "rev-list", "--reverse", ref)
		if err != nil {
			return nil, err
		}
		commits := []string{}
		for i, sha := range strings.Fields(listed) {
			if i < len(g.seeded) && g.seeded[i] == sha {
				commits = append(commits, "as before")
				continue
			}
			about, err := g.git(g.bare, nil, "log", "-1", "--format=%an <%ae>: %B", sha)
			if err != nil {
				return nil, err
			}
			tree, err := g.git(g.bare, nil, "ls-tree", "-r", "-z", sha)
			if err != nil {
				return nil, err
			}
			files := []string{}
			for _, item := range strings.Split(strings.Trim(tree, "\x00"), "\x00") {
				meta, name, ok := strings.Cut(item, "\t")
				parts := strings.Fields(meta)
				if !ok || len(parts) != 3 {
					continue
				}
				content, err := g.git(g.bare, nil, "cat-file", "blob", parts[2])
				if err != nil {
					return nil, err
				}
				files = append(files, parts[0]+" "+name+"\n"+content)
			}
			sort.Strings(files)
			commits = append(commits, strings.TrimSpace(about)+"\n"+strings.Join(files, "\n"))
		}
		out[strings.TrimPrefix(ref, "refs/heads/")] = commits
	}
	return out, nil
}

func (g *gitRemote) waitForPush(before string, limit time.Duration) error {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if now := g.heads(); now != "" && now != before {
			return nil
		}
	}
	return errors.New("nothing was pushed")
}
