package command

import (
	"crypto/tls"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
)

const (
	bindName  = "GUNICORN_BIND"
	graceName = "GUNICORN_GRACEFUL_TIMEOUT"
	argsName  = "GUNICORN_CMD_ARGS"
)

var (
	otherApp  = regexp.MustCompile(`^[A-Za-z_][\w.]*(?::[A-Za-z_][\w.]*(?:\(.*\))?)?$`)
	longName  = map[string]string{"-c": "--config", "-b": "--bind", "-e": "--env", "-u": "--user", "-g": "--group"}
	withValue = []string{"-c", "-w", "-k", "-p", "-t", "-m", "-n", "--bind", "--env", "--user", "--group", "--config", "--workers", "--worker-class", "--threads",
		"--timeout", "--pid", "--umask", "--name", "--backlog", "--worker-connections", "--max-requests", "--max-requests-jitter", "--graceful-timeout", "--keep-alive",
		"--limit-request-line", "--limit-request-fields", "--limit-request-field_size", "--chdir", "--worker-tmp-dir", "--forwarded-allow-ips", "--proxy-allow-from",
		"--access-logfile", "--access-logformat", "--error-logfile", "--log-file", "--log-level", "--logger-class", "--log-config", "--log-config-json",
		"--log-syslog-to", "--log-syslog-prefix", "--log-syslog-facility", "--statsd-host", "--statsd-prefix", "--dogstatsd-tags", "--pythonpath", "--paste", "--paster",
		"--reload-engine", "--reload-extra-file", "--control-socket", "--certfile", "--keyfile", "--ca-certs", "--cert-reqs", "--ssl-version", "--ciphers"}
	clientAuth = map[string]tls.ClientAuthType{"": tls.NoClientCert, "0": tls.NoClientCert, "1": tls.VerifyClientCertIfGiven, "2": tls.RequireAndVerifyClientCert}
)

type gunicornArgs struct {
	bind, env []string
	last      map[string]string
	app       string
}

func parseGunicorn(args []string) (gunicornArgs, error) {
	g := gunicornArgs{last: map[string]string{}}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			g.app = arg
			continue
		}
		name, value, has := strings.Cut(arg, "=")
		if !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			name, value, has = arg[:2], strings.TrimPrefix(arg[2:], "="), true
		}
		if long := longName[name]; long != "" {
			name = long
		}
		if name = whole(name); !has && slices.Contains(withValue, name) {
			if i++; i >= len(args) {
				return g, fmt.Errorf("%s needs a value", name)
			}
			value = args[i]
		}
		switch name {
		case "--bind":
			g.bind = append(g.bind, strings.Split(value, ",")...)
		case "--env":
			g.env = append(g.env, value)
		default:
			g.last[name] = value
		}
	}
	return g, nil
}

func whole(name string) string {
	if len(name) < 3 || name == "--reload" || slices.Contains(withValue, name) {
		return name
	}
	found := slices.DeleteFunc(slices.Clone(withValue), func(known string) bool { return !strings.HasPrefix(known, name) })
	if len(found) == 1 {
		return found[0]
	}
	return name
}

func words(s string) ([]string, error) {
	var out []string
	var word strings.Builder
	in, quote, escaped := false, rune(0), false
	for _, r := range s {
		switch {
		case escaped:
			if quote == '"' && r != '"' && r != '\\' {
				word.WriteByte('\\')
			}
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'':
			escaped, in = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'':
			quote, in = r, true
		case strings.ContainsRune(" \t\r\n", r):
			if in {
				out = append(out, word.String())
				word.Reset()
				in = false
			}
		default:
			word.WriteRune(r)
			in = true
		}
	}
	if quote != 0 || escaped {
		return nil, errors.New("a quote is not closed")
	}
	if in {
		out = append(out, word.String())
	}
	return out, nil
}

func (c *Command) gunicornOptions(args []string) (gunicornArgs, error) {
	g, err := parseGunicorn(args)
	if err != nil {
		return g, err
	}
	raw := c.env(argsName)
	more, err := words(raw)
	if err != nil {
		return g, fmt.Errorf("%s: %w", argsName, err)
	}
	below, err := parseGunicorn(more)
	if err != nil {
		return g, fmt.Errorf("%s: %w", argsName, err)
	}
	named := g.last["--config"]
	if named == "" {
		named = below.last["--config"]
	}
	if len(g.bind) == 0 {
		g.bind = below.bind
	}
	if len(g.env) == 0 {
		g.env = below.env
	}
	for name, value := range below.last {
		if _, given := g.last[name]; !given {
			g.last[name] = value
		}
	}
	if g.anotherApp() {
		return g, nil
	}
	file, err := c.configFile(named)
	if err != nil {
		return g, err
	}
	if err := g.under(file); err != nil {
		return g, err
	}
	if raw == "" {
		return g, nil
	}
	return g, c.Setenv(argsName, "")
}

func (g gunicornArgs) anotherApp() bool {
	return g.app != "" && g.app != "app" && !strings.HasPrefix(g.app, "app:") && otherApp.MatchString(g.app)
}

func (g gunicornArgs) files() (launcher.TLSFiles, error) {
	auth, known := clientAuth[strings.TrimSpace(g.last["--cert-reqs"])]
	files := launcher.TLSFiles{Cert: g.last["--certfile"], Key: g.last["--keyfile"], ClientCAs: g.last["--ca-certs"], ClientAuth: auth}
	switch {
	case !known:
		return files, errors.New("--cert-reqs must be 0, 1 or 2")
	case files.Cert == "" && files.Key != "":
		return files, errors.New("--keyfile needs --certfile")
	case files.Cert == "" && (files.ClientCAs != "" || auth != tls.NoClientCert):
		return files, errors.New("--ca-certs and --cert-reqs need --certfile and --keyfile")
	case files.ClientCAs == "" && auth != tls.NoClientCert:
		return files, errors.New("--cert-reqs needs --ca-certs")
	}
	for _, path := range []*string{&files.Cert, &files.Key, &files.ClientCAs} {
		if *path == "" || filepath.IsAbs(*path) {
			continue
		}
		full, err := filepath.Abs(filepath.Join(g.last["--chdir"], *path))
		if err != nil {
			return files, err
		}
		*path = full
	}
	return files, nil
}

func (c *Command) gunicorn(args []string) int {
	where := "Remove 'command:' from the compose file"
	if c.env("TM_APP_DIR") != "" {
		where = "docs/linux.md shows a unit that starts the program directly"
	}
	return c.gunicornWith(args, "The start command 'gunicorn' is not needed since version 2. "+where)
}

func (c *Command) gunicornWith(args []string, hint string) int {
	g, err := c.gunicornOptions(args)
	if err != nil {
		return c.fail(2, "%v.", err)
	}
	if g.anotherApp() {
		return c.fail(2, "This is not gunicorn. Traefik Manager keeps this name for its own old start command only.")
	}
	files, err := g.files()
	if err != nil {
		return c.fail(2, "%v.", err)
	}
	for _, kv := range g.env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return c.fail(2, "--env needs NAME=value.")
		}
		if err := c.Setenv(name, value); err != nil {
			return c.fail(2, "--env: %v.", err)
		}
	}
	if len(g.bind) > 0 {
		if err := c.Setenv(bindName, strings.TrimSpace(g.bind[0])); err != nil {
			return c.fail(2, "--bind: %v.", err)
		}
	}
	if grace := g.last["--graceful-timeout"]; grace != "" {
		if err := c.Setenv(graceName, grace); err != nil {
			return c.fail(2, "--graceful-timeout: %v.", err)
		}
	}
	if _, groups := g.last["--initgroups"]; g.last["--user"] != "" || g.last["--group"] != "" {
		if err := c.Become(g.last["--user"], g.last["--group"], groups); err != nil {
			return c.fail(2, "--user, --group: %v.", err)
		}
	}
	warn := launcher.WarnLogger(launcher.NewLevelLogger(c.Stderr, c.env("LOG_LEVEL")))
	warn.Printf("%s. Only the address, the HTTPS files, --graceful-timeout, --env, --user and --group still count", hint)
	if len(g.bind) > 1 {
		warn.Printf("Only the first address of --bind is used")
	}
	if g.last["--ssl-version"] != "" || g.last["--ciphers"] != "" {
		warn.Printf("--ssl-version and --ciphers are ignored, HTTPS uses TLS 1.2 or newer")
	}
	return c.Serve(files)
}
