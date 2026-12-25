package agentcorpus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	MainKey    = "corpus-main-key-0123456789abcdef"
	patience   = 40 * time.Second
	idleFor    = 1500 * time.Millisecond
	retries    = 6
	backupsDir = "backups/backups"
)

var (
	errTooSlow   = errors.New("the machine was too slow for a step with a time limit")
	errPortTaken = errors.New("the port was taken")
)

type Agent struct {
	Bin     string
	Version string
	Waits   bool
}

type rig struct {
	c       *Case
	agent   Agent
	root    string
	other   string
	key     string
	port    int
	cmd     *exec.Cmd
	out     *lockedBuffer
	done    chan struct{}
	fakes   map[string]*fake
	remote  *gitRemote
	tools   *gitRemote
	steady  *steady
	before  map[string]string
	started time.Time
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type Result struct {
	Record *Record
	Log    string
}

func Run(a Agent, c *Case) (*Result, error) {
	var err error
	for range retries {
		var out *Result
		if out, err = runOnce(a, c); err == nil {
			return out, nil
		}
		if !errors.Is(err, errTooSlow) && !errors.Is(err, errPortTaken) {
			break
		}
	}
	return nil, fmt.Errorf("%s: %w", c.ID(), err)
}

func runOnce(a Agent, c *Case) (*Result, error) {
	base, err := os.MkdirTemp("", "tmc-")
	if err != nil {
		return nil, err
	}
	r := &rig{c: c, agent: a, root: filepath.Join(base, "a"), other: filepath.Join(base, "b"), key: MainKey, fakes: map[string]*fake{}, out: &lockedBuffer{}, done: make(chan struct{})}
	defer func() {
		r.stop()
		filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				os.Chmod(path, 0o700)
			}
			return nil
		})
		os.RemoveAll(base)
	}()
	record, err := r.run()
	if err != nil {
		return nil, fmt.Errorf("%w\n%s", err, r.out)
	}
	return &Result{Record: record, Log: r.out.String()}, nil
}

func (r *rig) expand(s string) string {
	pairs := []string{"{D}", r.root}
	for name, f := range r.fakes {
		scheme := "http"
		if f.service.TLS {
			scheme = "https"
		}
		pairs = append(pairs, "{"+name+"}", scheme+"://"+f.addr, "{"+name+" address}", f.addr)
	}
	if r.remote != nil {
		pairs = append(pairs, "{git}", r.remote.url(), "{git address}", r.remote.addr)
	}
	for sha, name := range r.steady.commits {
		name = strings.Trim(name, "<>")
		pairs = append(pairs, "{"+name+"}", sha, "{"+name+" short}", sha[:8])
	}
	s = strings.NewReplacer(pairs...).Replace(s)
	for name, shown := range r.steady.backups {
		s = strings.ReplaceAll(s, "{"+strings.NewReplacer("<", "", ">", "").Replace(shown)+"}", name)
	}
	return s
}

func (r *rig) place(tree Tree) error {
	var folders []string
	for _, name := range sorted(tree) {
		f, path := tree[name], filepath.Join(r.root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		var err error
		switch {
		case f.Dir:
			folders = append(folders, name)
			err = os.MkdirAll(path, 0o755)
		case f.Link != "":
			err = os.Symlink(f.Link, path)
		case f.Pipe:
			err = syscall.Mkfifo(path, 0o644)
		default:
			if err = os.WriteFile(path, []byte(r.expand(f.Text)), 0o600); err == nil {
				err = os.Chmod(path, f.Mode)
			}
		}
		if err != nil {
			return err
		}
		if !f.Dir && f.Link == "" {
			old := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
			if err := os.Chtimes(path, old, old); err != nil {
				return err
			}
		}
	}
	for _, name := range folders {
		if err := os.Chmod(filepath.Join(r.root, name), tree[name].Mode); err != nil {
			return err
		}
	}
	return nil
}

func (r *rig) prepare() error {
	for _, dir := range []string{r.root, r.other, filepath.Join(r.root, "config"), filepath.Join(r.root, "tmp")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	r.steady = &steady{backups: map[string]string{}, commits: map[string]string{}, version: r.agent.Version}
	services := map[string]*Service{"traefik": r.c.Traefik, "lapi": r.c.LAPI, "docker": r.c.Docker, "proxy": r.c.Proxy}
	var keys *certificates
	for _, s := range services {
		if s != nil && s.TLS && keys == nil {
			var err error
			if keys, err = writeCertificates(filepath.Join(r.root, "tls")); err != nil {
				return err
			}
		}
	}
	for _, name := range sorted(services) {
		if services[name] == nil {
			continue
		}
		f, err := startFake(name, services[name], r.root, keys)
		if err != nil {
			return err
		}
		r.fakes[name] = f
	}
	if r.c.Git != nil {
		var err error
		if r.remote, err = startRemote(r.c.Git, r.other); err != nil {
			return err
		}
		if r.c.Git.Clone {
			if err := r.remote.clone(filepath.Join(r.root, "backups", "git-repo")); err != nil {
				return err
			}
		}
	}
	r.tools = r.remote
	if r.tools == nil {
		var err error
		if r.tools, err = newRemote(nil, r.other); err != nil {
			return err
		}
	}
	return r.place(r.c.Files)
}

func (r *rig) environ() []string {
	env := map[string]string{
		"PATH": os.Getenv("PATH"), "HOME": r.other, "TMPDIR": filepath.Join(r.root, "tmp"), "TZ": "UTC", "LC_ALL": "C",
		"GIT_CONFIG_GLOBAL": r.tools.config, "GIT_CONFIG_NOSYSTEM": "1",
		"TMA_API_KEY": r.key, "TMA_PORT": strconv.Itoa(r.port), "CONFIG_PATH": "{D}/config", "BACKUP_DIR": "{D}/backups", "TMA_RATE_LIMIT": "1000000", "TRAEFIK_API_URL": "http://127.0.0.1:1",
	}
	if r.fakes["traefik"] != nil {
		env["TRAEFIK_API_URL"] = "{traefik}"
	}
	for k, v := range r.c.Env {
		env[k] = v
	}
	var out []string
	for _, k := range sorted(env) {
		out = append(out, k+"="+r.expand(env[k]))
	}
	return out
}

func listener(port int) string {
	for _, table := range []string{"/proc/net/tcp6", "/proc/net/tcp"} {
		b, _ := os.ReadFile(table)
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) > 9 && f[3] == "0A" && strings.HasSuffix(f[1], fmt.Sprintf(":%04X", port)) {
				return "socket:[" + f[9] + "]"
			}
		}
	}
	return ""
}

func owns(pid int, socket string) bool {
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if to, _ := os.Readlink(filepath.Join(dir, e.Name())); to == socket {
			return true
		}
	}
	return false
}

func Listening(pid, port int) bool {
	socket := listener(port)
	return socket != "" && owns(pid, socket)
}

var nextPort atomic.Int64

func init() { nextPort.Store(int64(10000 + rand.IntN(20000))) }

func pickPort() (int, error) {
	for range 500 {
		port := int(10000 + nextPort.Add(1)%20000)
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			ln.Close()
			return port, nil
		}
	}
	return 0, errors.New("no free port")
}

func (r *rig) start() error {
	var err error
	if r.port, err = pickPort(); err != nil {
		return err
	}
	r.started = time.Now()
	r.cmd = exec.Command("/bin/sh", "-c", `umask 022; exec "$0"`, r.agent.Bin)
	r.cmd.Dir = r.root
	r.cmd.Env = r.environ()
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.out
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	r.cmd.WaitDelay = 2 * time.Second
	if err := r.cmd.Start(); err != nil {
		r.cmd = nil
		return err
	}
	go func() { r.cmd.Wait(); close(r.done) }()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		select {
		case <-r.done:
			if strings.Contains(r.out.String(), "address already in use") {
				return errPortTaken
			}
			return errors.New("the agent ended at the start")
		default:
		}
		if Listening(r.cmd.Process.Pid, r.port) {
			return nil
		}
	}
	return errors.New("the agent did not listen")
}

func (r *rig) stop() {
	if r.cmd != nil {
		syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
		<-r.done
	}
	for _, f := range r.fakes {
		f.srv.Close()
	}
	if r.remote != nil && r.remote.srv != nil {
		r.remote.srv.Close()
	}
}

func (r *rig) children() bool {
	listed, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", r.cmd.Process.Pid))
	for _, path := range listed {
		if b, _ := os.ReadFile(path); len(bytes.TrimSpace(b)) > 0 {
			return true
		}
	}
	return false
}

func until(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); ; time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

func (r *rig) quiet() bool {
	last := time.Now()
	return until(patience, func() bool {
		if r.children() {
			last = time.Now()
		}
		return time.Since(last) > idleFor
	})
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func (r *rig) send(s *Step) (*reply, error) {
	method, path, ok := strings.Cut(r.expand(s.Do), " ")
	if !ok {
		return nil, fmt.Errorf("bad step %q", s.Do)
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	address := fmt.Sprintf("127.0.0.1:%d", r.port)
	var content io.Reader = strings.NewReader(r.expand(s.Body))
	if s.Chunked {
		content = io.MultiReader(content)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+address, content)
	if err != nil {
		return nil, err
	}
	req.URL = &url.URL{Scheme: "http", Host: address, Opaque: path}
	switch s.Key {
	case "":
		req.Header.Set("X-Api-Key", r.key)
	case "none":
	default:
		req.Header.Set("X-Api-Key", s.Key)
	}
	for k, v := range s.Header {
		req.Header.Set(k, r.expand(v))
	}
	if s.Declare > 0 {
		return declare(req, path, s.Declare)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return &reply{resp.StatusCode, resp.Header, b}, nil
}

func declare(req *http.Request, path string, size int) (*reply, error) {
	conn, err := net.Dial("tcp", req.URL.Host)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(patience))
	head := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n", req.Method, path, req.URL.Host, size)
	for _, k := range sorted(req.Header) {
		head += k + ": " + req.Header.Get(k) + "\r\n"
	}
	if _, err := io.WriteString(conn, head+"\r\n"); err != nil {
		return nil, err
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return &reply{resp.StatusCode, resp.Header, b}, err
}

type event struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (r *rig) events() ([]event, bool) {
	a, err := r.send(&Step{Do: "GET /api/events"})
	if err != nil || a.status != 200 {
		return nil, false
	}
	var out struct {
		Events []event `json:"events"`
	}
	return out.Events, json.Unmarshal(a.body, &out) == nil
}

func (r *rig) waitFor(what, heads string) error {
	kind, arg, _ := strings.Cut(what, ":")
	switch kind {
	case "push":
		if err := r.remote.waitForPush(heads, patience); err != nil {
			return err
		}
		r.quiet()
		return nil
	case "idle":
		if !r.quiet() {
			return errors.New("the agent never got quiet")
		}
		return nil
	case "event":
		if !until(patience, func() bool {
			list, _ := r.events()
			for _, e := range list {
				if strings.Contains(e.Kind+": "+e.Message, arg) {
					return true
				}
			}
			return false
		}) {
			return errors.New("no such event: " + arg)
		}
		return nil
	case "file":
		name, part, _ := strings.Cut(arg, ":")
		find := regexp.MustCompile(part)
		if !until(patience, func() bool {
			b, _ := os.ReadFile(filepath.Join(r.root, name))
			return find.Match(b)
		}) {
			return errors.New("the file never held " + part)
		}
		return nil
	}
	return fmt.Errorf("unknown wait %q", what)
}

var restarts = regexp.MustCompile(`"restart(ing|ed)":\s*true`)

func (r *rig) waitForRestart(posts, refused, events int) error {
	docker := r.fakes["docker"]
	if docker == nil {
		return nil
	}
	if !until(patience, func() bool { _, p, _ := docker.counts(); return p > posts }) {
		return errors.New("Docker was never asked to restart")
	}
	if _, _, now := docker.counts(); now > refused {
		if !until(patience, func() bool { list, ok := r.events(); return !ok || len(list) > events }) {
			return errors.New("the failed restart was never reported")
		}
	}
	return nil
}

func (r *rig) backupNames() []string {
	entries, _ := os.ReadDir(filepath.Join(r.root, backupsDir))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func (r *rig) clone() string { return filepath.Join(r.root, "backups", "git-repo") }

func (r *rig) learn() {
	r.steady.noteBackups(r.backupNames())
	pairs := []string{r.root, "<D>", r.other, "<elsewhere>", r.key, "<main key>", fmt.Sprintf("127.0.0.1:%d", r.port), "<agent>"}
	for name, f := range r.fakes {
		if f.service.Socket == "" {
			pairs = append(pairs, f.addr, "<"+name+">")
		}
	}
	if r.remote != nil {
		pairs = append(pairs, r.remote.addr, "<git>")
	}
	r.steady.commits = r.tools.names(r.clone())
	r.steady.pairs = pairs
}

func (r *rig) take() []string {
	var out []string
	for _, name := range sorted(r.fakes) {
		out = append(out, r.fakes[name].take()...)
	}
	if r.remote != nil {
		out = append(out, r.remote.take()...)
	}
	for i := range out {
		out[i] = short(r.steady.text(out[i]))
	}
	return out
}

func (r *rig) step(s *Step) (*Answer, error) {
	began := time.Now()
	if s.Pause > 0 {
		time.Sleep(s.Pause)
	}
	for _, name := range s.Remove {
		os.Remove(filepath.Join(r.root, r.expand(name)))
	}
	if err := r.place(s.Change); err != nil {
		return nil, err
	}
	if s.Fresh {
		now := time.Now()
		time.Sleep(now.Truncate(time.Second).Add(time.Second + 5*time.Millisecond).Sub(now))
	}
	heads := ""
	if r.remote != nil {
		heads = r.remote.heads()
	}
	posts, refused, known := 0, 0, 0
	if d := r.fakes["docker"]; d != nil {
		_, posts, refused = d.counts()
		list, _ := r.events()
		known = len(list)
	}
	a, err := r.send(s)
	for end := time.Now().Add(patience); err == nil && s.Until != "" && !strings.Contains(string(a.body), s.Until) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
		a, err = r.send(s)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.Do, err)
	}
	out := &Answer{Do: s.Do, Status: a.status, Header: map[string]string{}}
	if restarts.Match(a.body) {
		if err := r.waitForRestart(posts, refused, known); err != nil {
			out.Missed = err.Error()
		}
	}
	if s.Wait != "" {
		if err := r.waitFor(s.Wait, heads); err != nil {
			out.Missed = err.Error()
		}
	}
	if s.Within > 0 && !r.agent.Waits && time.Since(began) > s.Within {
		return nil, errTooSlow
	}
	r.learn()
	for k, v := range a.header {
		if k != "Date" && k != "Content-Length" && k != "Connection" {
			out.Header[k] = r.steady.text(strings.Join(v, ", "))
		}
	}
	if n, err := strconv.Atoi(out.Header["Retry-After"]); err == nil && n >= 1 && n <= 60 {
		out.Header["Retry-After"] = "<seconds>"
	}
	method, path, _ := strings.Cut(s.Do, " ")
	out.JSON, out.Text = r.steady.body(method, path, a.header.Get("Content-Type"), a.body)
	out.Sent = r.take()
	return out, nil
}

var skipped = map[string]bool{"backups/git-repo": true, "backups/.git-push.lock": true, "backups/.acme-store.lock": true}

func (r *rig) snapshot() (map[string]string, error) {
	out := map[string]string{}
	var walk func(rel string) error
	walk = func(rel string) error {
		full := filepath.Join(r.root, rel)
		info, err := os.Lstat(full)
		if err != nil {
			return err
		}
		perm := fmt.Sprintf("%04o", info.Mode().Perm())
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			to, err := os.Readlink(full)
			out[rel] = "link to " + to
			return err
		case info.IsDir():
			if rel != "." {
				out[rel] = "folder " + perm
			}
			if info.Mode().Perm()&0o500 != 0o500 {
				os.Chmod(full, 0o700)
				defer os.Chmod(full, info.Mode().Perm())
			}
			entries, err := os.ReadDir(full)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if name := filepath.Join(rel, e.Name()); !skipped[name] {
					if err := walk(name); err != nil {
						return err
					}
				}
			}
			return nil
		case !info.Mode().IsRegular():
			out[rel] = "special file"
			return nil
		}
		if info.Mode().Perm()&0o400 == 0 {
			os.Chmod(full, 0o600)
			defer os.Chmod(full, info.Mode().Perm())
		}
		b, err := os.ReadFile(full)
		out[rel] = perm + " " + string(b)
		return err
	}
	return out, walk(".")
}

func (r *rig) run() (*Record, error) {
	if err := r.prepare(); err != nil {
		return nil, err
	}
	var err error
	if r.before, err = r.snapshot(); err != nil {
		return nil, err
	}
	if err := r.start(); err != nil {
		return nil, err
	}
	if d := r.fakes["docker"]; d != nil && r.c.Env["RESTART_METHOD"] == "proxy" && !strings.HasPrefix(r.c.Env["DOCKER_HOST"], "unix:") && r.c.Env["DOCKER_HOST"] != "" {
		until(5*time.Second, func() bool { n, _, _ := d.counts(); return n > 0 })
	}
	r.learn()
	out := &Record{Start: r.take()}
	for i := range r.c.Steps {
		a, err := r.step(&r.c.Steps[i])
		if err != nil {
			return nil, err
		}
		out.Steps = append(out.Steps, *a)
	}
	if list, ok := r.events(); ok {
		for _, e := range list {
			out.Events = append(out.Events, r.steady.text(e.Kind+": "+e.Message))
		}
	}
	select {
	case <-r.done:
		return nil, errors.New("the agent ended")
	default:
	}
	until(5*time.Second, func() bool {
		left, _ := filepath.Glob(filepath.Join(r.root, "backups", "*.tmp-*"))
		return len(left) == 0
	})
	syscall.Kill(-r.cmd.Process.Pid, syscall.SIGKILL)
	<-r.done
	after, err := r.snapshot()
	if err != nil {
		return nil, err
	}
	r.learn()
	out.Files = map[string]string{}
	for path, v := range after {
		if r.before[path] != v {
			out.Files[r.steady.text(path)] = short(r.steady.text(v))
		}
	}
	for path := range r.before {
		if _, ok := after[path]; !ok {
			out.Files[r.steady.text(path)] = "gone"
		}
	}
	return out, r.recordGit(out)
}

func (r *rig) recordGit(out *Record) error {
	clone := r.clone()
	_, err := os.Stat(filepath.Join(clone, ".git"))
	if r.remote == nil && err != nil {
		return nil
	}
	history, failed := r.tools.history()
	if failed != nil {
		return failed
	}
	for branch, commits := range history {
		for i := range commits {
			commits[i] = r.steady.text(commits[i])
		}
		history[branch] = commits
	}
	out.Remote = history
	if err != nil {
		out.Clone = "none"
		return nil
	}
	head, err := r.tools.git(clone, nil, "rev-parse", "HEAD")
	if err != nil {
		out.Clone = "no commit"
		return nil
	}
	branch, _ := r.tools.git(clone, nil, "symbolic-ref", "--short", "HEAD")
	out.Clone = branch + " at " + r.steady.text(head)
	return nil
}
