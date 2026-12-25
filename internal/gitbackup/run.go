package gitbackup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/childproc"
)

const (
	commandTimeout = 30 * time.Second
	lookupTimeout  = 10 * time.Second
	stopGrace      = 2 * time.Second
	maxOutput      = 32 << 20
	maxErrors      = 64 << 10
)

type Identity struct{ Name, Email string }

var (
	Host  = Identity{"Traefik Manager", "traefik-manager@localhost"}
	Agent = Identity{"Traefik Manager Agent", "traefik-manager-agent@localhost"}
)

type Runner struct {
	BackupDir string
	Author    Identity
	Resolver  Resolver
	Environ   func() []string
	Now       func() time.Time
	Timeout   time.Duration
	Info      *log.Logger
	Warn      *log.Logger

	warned sync.Map
}

type Remote struct {
	URL, Branch, Username, Token string

	ExactBranch bool
}

func (r *Runner) resolver() Resolver {
	if r.Resolver != nil {
		return r.Resolver
	}
	return net.DefaultResolver
}

func (r *Runner) environ() []string {
	if r.Environ != nil {
		return r.Environ()
	}
	return os.Environ()
}

func (r *Runner) getenv(name string) (string, bool) {
	value, found := "", false
	for _, kv := range r.environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			value, found = v, true
		}
	}
	return value, found
}

func (r *Runner) warnf(format string, args ...any) {
	if r.Warn != nil {
		r.Warn.Printf(format, args...)
	}
}

var hardening = []string{
	"protocol.ext.allow=never",
	"protocol.file.allow=user",
	"protocol.fd.allow=user",
	"credential.helper=",
	"http.followRedirects=false",
	"core.hooksPath=/dev/null",
	"core.symlinks=false",
	"core.fsmonitor=false",
	"core.quotePath=false",
	"submodule.recurse=false",
	"gc.auto=0",
	"maintenance.auto=false",
}

var droppedEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_OBJECT_DIRECTORY": true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_COMMON_DIR": true, "GIT_NAMESPACE": true, "GIT_EXTERNAL_DIFF": true,
	"GIT_ASKPASS": true, "GIT_ASKPASS_USER": true, "GIT_ASKPASS_PASS": true, "GIT_ASKPASS_SCHEME": true, "GIT_ASKPASS_HOST": true,
	"GIT_CURL_VERBOSE": true, "GIT_PAGER": true, "PAGER": true, "LC_ALL": true, "LANGUAGE": true,
}

type call struct {
	repo    *clone
	cwd     string
	args    []string
	config  []string
	env     []string
	stdin   []byte
	remote  *Remote
	plain   bool
	timeout time.Duration
	max     int
}

type result struct {
	out     []byte
	err     string
	code    int
	timeout bool
	cut     bool
}

type limited struct {
	buf  bytes.Buffer
	max  int
	cut  bool
	stop func()
}

func (l *limited) Write(p []byte) (int, error) {
	room := l.max - l.buf.Len()
	if len(p) > room {
		l.buf.Write(p[:max(room, 0)])
		if !l.cut && l.stop != nil {
			l.stop()
		}
		l.cut = true
		return len(p), nil
	}
	l.buf.Write(p)
	return len(p), nil
}

func (r *Runner) git(ctx context.Context, c call) result {
	timeout := c.timeout
	if timeout == 0 {
		timeout = r.Timeout
	}
	if timeout == 0 {
		timeout = commandTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var args []string
	if !c.plain {
		for _, item := range append(append([]string{}, hardening...), c.config...) {
			args = append(args, "-c", item)
		}
	}
	cmd := exec.CommandContext(ctx, "git", append(args, c.args...)...)
	env, files, done := r.commandEnv(c)
	defer done()
	cmd.Env, cmd.ExtraFiles = env, files
	switch {
	case c.cwd != "":
		cmd.Dir = c.cwd
	case c.repo != nil:
		cmd.Dir = held(c.repo.dir)
	default:
		cmd.Dir = "/"
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	signalGroup := func(sig syscall.Signal) error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, sig)
	}
	cmd.Cancel = func() error { return signalGroup(syscall.SIGTERM) }
	cmd.WaitDelay = stopGrace
	if c.stdin != nil {
		cmd.Stdin = bytes.NewReader(c.stdin)
	}
	limit := c.max
	if limit == 0 {
		limit = maxOutput
	}
	out := &limited{max: limit, stop: cancel}
	errs := &limited{max: maxErrors}
	cmd.Stdout, cmd.Stderr = out, errs
	err := childproc.Run(cmd)
	if ctx.Err() != nil {
		signalGroup(syscall.SIGKILL)
	}
	res := result{out: out.buf.Bytes(), err: strings.TrimSpace(pyText(errs.buf.Bytes())), cut: out.cut}
	if c.repo != nil {
		res.err = strings.ReplaceAll(res.err, inChild(0), filepath.Join(c.repo.path, ".git"))
	}
	res.timeout = !out.cut && errors.Is(ctx.Err(), context.DeadlineExceeded)
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		res.code = exit.ExitCode()
	default:
		res.code = -1
		if res.err == "" && !errors.As(err, &exit) {
			res.err = err.Error()
		}
	}
	return res
}

func (r *Runner) commandEnv(c call) (env []string, files []*os.File, done func()) {
	done = func() {}
	pinnedSSH := false
	for _, item := range c.config {
		pinnedSSH = pinnedSSH || strings.HasPrefix(item, "core.sshCommand=")
	}
	for _, kv := range r.environ() {
		k, _, _ := strings.Cut(kv, "=")
		if droppedEnv[k] || strings.HasPrefix(k, "GIT_TRACE") || (pinnedSSH && (k == "GIT_SSH_COMMAND" || k == "GIT_SSH")) {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, c.env...)
	switch {
	case c.repo != nil:
		files = append(files, c.repo.git)
		env = append(env, "GIT_DIR="+inChild(0))
	case c.cwd != "":
		env = append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(c.cwd), "GIT_DISCOVERY_ACROSS_FILESYSTEM=0")
	default:
		env = append(env, "GIT_DIR=/dev/null")
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "GIT_PAGER=cat",
		"GIT_AUTHOR_NAME="+r.Author.Name, "GIT_AUTHOR_EMAIL="+r.Author.Email,
		"GIT_COMMITTER_NAME="+r.Author.Name, "GIT_COMMITTER_EMAIL="+r.Author.Email)
	if c.remote == nil || c.remote.Token == "" {
		return append(env, "GIT_ASKPASS="), files, done
	}
	scheme, host, ok := askpassTarget(c.remote.URL)
	if !ok || strings.ContainsRune(c.remote.Token+c.remote.Username, 0) {
		return append(env, "GIT_ASKPASS="), files, done
	}
	helper, err := r.askpass()
	if err != nil {
		r.warnf("Git credentials not used: the askpass helper could not be written")
		return append(env, "GIT_ASKPASS="), files, done
	}
	user := c.remote.Username
	if user == "" {
		user = "git"
	}
	env = append(env, "GIT_ASKPASS="+inChild(len(files)), "GIT_ASKPASS_USER="+user, "GIT_ASKPASS_PASS="+c.remote.Token,
		"GIT_ASKPASS_SCHEME="+scheme, "GIT_ASKPASS_HOST="+host)
	return env, append(files, helper), func() { helper.Close() }
}

const askpassScript = "#!/bin/sh\n" +
	"if [ -z \"${GIT_ASKPASS_SCHEME+x}${GIT_ASKPASS_HOST+x}\" ]; then\n" +
	"  case \"$1\" in\n" +
	"    *Username*) printf '%s' \"$GIT_ASKPASS_USER\" ;;\n" +
	"    *) printf '%s' \"$GIT_ASKPASS_PASS\" ;;\n" +
	"  esac\n" +
	"  exit\n" +
	"fi\n" +
	"p=$(printf '%s' \"$1\" | tr 'A-Z' 'a-z')\n" +
	"o=\"$GIT_ASKPASS_SCHEME://$GIT_ASKPASS_HOST\"\n" +
	"case \"$p\" in\n" +
	"  \"username for '$o': \"|\"username for '$o/\"*) printf '%s' \"$GIT_ASKPASS_USER\" ;;\n" +
	"  \"password for '$o': \"|\"password for '$o/\"*|\"password for '$GIT_ASKPASS_SCHEME://\"*\"@$GIT_ASKPASS_HOST': \"" +
	"|\"password for '$GIT_ASKPASS_SCHEME://\"*\"@$GIT_ASKPASS_HOST/\"*) printf '%s' \"$GIT_ASKPASS_PASS\" ;;\n" +
	"esac\n"

func (r *Runner) askpass() (*os.File, error) {
	path := filepath.Join(r.BackupDir, ".git-askpass.sh")
	if err := os.MkdirAll(r.BackupDir, 0o777); err != nil {
		return nil, err
	}
	base, err := r.openBase()
	if err != nil {
		return nil, err
	}
	defer base.Close()
	if f, err := openOwn(base, ".git-askpass.sh", path, 0); err == nil {
		if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Mode().Perm() == 0o700 {
			if b, err := io.ReadAll(io.LimitReader(f, int64(len(askpassScript))+1)); err == nil && string(b) == askpassScript {
				return f, nil
			}
		}
		f.Close()
	}
	tmp, err := os.CreateTemp(held(base), ".git-askpass-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(askpassScript)
	if err == nil {
		err = tmp.Chmod(0o700)
	}
	var f *os.File
	if err == nil {
		f, err = os.Open(held(tmp))
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(held(base), ".git-askpass.sh"))
	}
	if err != nil {
		if f != nil {
			f.Close()
		}
		return nil, err
	}
	return f, nil
}
