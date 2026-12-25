package command

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
)

type realConfig struct {
	Bind          []string
	Cert, Key, CA string
	Reqs          int
	User, Group   int
	Groups, Hook  bool
	Grace         int
	Chdir         string
	Env           map[string]string
}

type configCase struct {
	Name, Env string
	Args      []string
	Files     map[string]string
	Told      *realConfig
}

func configCases(t *testing.T) []configCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "config.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var out []configCase
	lines := bufio.NewScanner(zr)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var c configCase
		if err := json.Unmarshal(lines.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func filesIn(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func TestTheConfigFileCountsAsWithGunicorn(t *testing.T) {
	cases := configCases(t)
	if len(cases) < 500 {
		t.Fatalf("only %d cases", len(cases))
	}
	var answers strings.Builder
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			dir := filesIn(t, c.Files)
			got := startedWith(map[string]string{"GUNICORN_BIND": "stays", argsName: c.Env}, c.Args...)
			text := "starts"
			if got.code == 2 {
				text = strings.TrimSpace(strings.ReplaceAll(got.text, dir, "<DIR>"))
			}
			fmt.Fprintf(&answers, "%s\t%s\n", c.Name, text)
			if got.code == 2 {
				return
			}
			if c.Told == nil {
				if c.Name != "value 3 chdir" && c.Name != "an error in the file" {
					t.Errorf("starts, gunicorn does not: %+v", got)
				}
				return
			}
			want := *c.Told
			at := func(p string) string {
				return strings.NewReplacer("<DIR>", dir, "<UP>", filepath.Dir(dir)).Replace(p)
			}
			files := launcher.TLSFiles{Cert: at(want.Cert), Key: at(want.Key), ClientCAs: at(want.CA), ClientAuth: []tls.ClientAuthType{tls.NoClientCert, tls.VerifyClientCertIfGiven, tls.RequireAndVerifyClientCert}[want.Reqs]}
			if got.files != files || want.Hook {
				t.Errorf("HTTPS files %+v, gunicorn has %+v, hook %v", got.files, files, want.Hook)
			}
			bind := "stays"
			if len(want.Bind) > 0 && want.Bind[0] != "127.0.0.1:8000" && !strings.HasPrefix(c.Name, "the shipped file") {
				bind = want.Bind[0]
			}
			grace, env := "", map[string]string{}
			if want.Grace != 30 {
				grace = fmt.Sprint(want.Grace)
			}
			for k, v := range got.env {
				if k != bindName && k != graceName && k != argsName {
					env[k] = v
				}
			}
			if got.env[bindName] != bind || got.env[graceName] != grace || !maps.Equal(env, want.Env) {
				t.Errorf("%v, gunicorn has %+v", got.env, want)
			}
			users := ""
			if want.User != 0 || want.Group != 0 {
				name := func(n int) string { return strings.TrimSuffix(fmt.Sprint(n), "0") }
				users = fmt.Sprint(name(want.User), ":", name(want.Group), " ", want.Groups)
			}
			if strings.Join(got.users, ",") != users {
				t.Errorf("users %v, gunicorn has %q", got.users, users)
			}
		})
	}
	golden := filepath.Join("testdata", "config-answers.txt")
	if os.Getenv("TM_WRITE_ANSWERS") != "" {
		os.WriteFile(golden, []byte(answers.String()), 0o644)
	}
	known, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(string(known), "\n"), strings.Split(answers.String(), "\n")
	if len(want) != len(got) {
		t.Fatalf("%d answers, %s has %d", len(got), golden, len(want))
	}
	for i := range want {
		if want[i] != got[i] {
			t.Errorf("got  %s\nwant %s", got[i], want[i])
		}
	}
}

const exampleHooks = `
import multiprocessing
import os

backlog = 2048
workers = multiprocessing.cpu_count() * 2 + 1
worker_class = 'sync'
worker_tmp_dir = "/dev/shm"
timeout = int(os.environ.get("GUNICORN_TIMEOUT", "30"))
spew = False
raw_env = [
    'DJANGO_SECRET_KEY=something',
    'SPAM=eggs',
]
pidfile = None
umask = 0
errorlog = '-'
loglevel = os.getenv('LOG_LEVEL', 'info')
access_log_format = '%(h)s %(l)s %(u)s %(t)s "%(r)s" %(s)s %(b)s "%(f)s" "%(a)s"'
proc_name = None
label = 'user'
logconfig_dict = {
    'version': 1,
    'formatters': {'group': {'format': '%(message)s user'}},
    'loggers': {'bind': {'level': 'INFO', 'handlers': ['user'], 'propagate': False}},
}

for k, v in os.environ.items():
    if k.startswith("GUNICORN_"):
        key = k.split('_', 1)[1].lower()

def post_fork(server, worker):
    """user"""
    server.log.info("Worker spawned (pid: %s, user %s, group %s)", worker.pid, os.getuid(), os.getgid())

def when_ready(server):
    server.log.info("Server is ready. Spawning workers, bind is %s", server.cfg.bind)
    server.log.info("\033[1mready\033[0m " + f"{server.address!r:>10} {{user}}")
    open('/tmp/app-initialized', 'w').close()

def worker_int(worker):
    import threading, sys, traceback
    id2name = {th.ident: th.name for th in threading.enumerate()}
    code = []
    for threadId, stack in sys._current_frames().items():
        code.append("\n# Thread: %s(%d)" % (id2name.get(threadId,""),
            threadId))
        for filename, lineno, name, line in traceback.extract_stack(stack):
            code.append('File: "%s", line %d, in %s' % (filename,
                lineno, name))
    worker.log.debug("\n".join(code))

def child_exit(server, worker):
    from prometheus_client import multiprocess
    multiprocess.mark_process_dead(worker.pid)

def pre_request(worker, req):
    stopped.set()
    gauge.set(worker.nr)
    worker.cfg.set("timeout", 5)
`

func TestUsualConfigFilesStillCount(t *testing.T) {
	filesIn(t, map[string]string{"own.py": exampleHooks + "bind = '127.0.0.1:8443'\n" + mutual})
	got := startedAs("gunicorn", nil, "-c", "own.py", "app:app")
	if got.code != 99 || got.files != mutualFiles || got.env[bindName] != "127.0.0.1:8443" || got.env["SPAM"] != "eggs" {
		t.Errorf("%+v", got)
	}
}

func TestNoneLeavesASettingUnset(t *testing.T) {
	filesIn(t, map[string]string{"own.py": "user = None\ngroup = None\ncertfile = None\nkeyfile = None\nca_certs = None\nbind = '127.0.0.1:8443'\n"})
	if got := startedAs("gunicorn", nil, "-c", "own.py", "app:app"); got.code != 99 || got.files != (launcher.TLSFiles{}) || got.env[bindName] != "127.0.0.1:8443" {
		t.Errorf("%+v", got)
	}
	if got := startedAs("gunicorn", nil, "-c", "own.py", "--certfile", "/c.pem", "--keyfile", "/k.pem", "app:app"); got.code != 99 || got.files.Cert != "/c.pem" {
		t.Errorf("with the option on the line: %+v", got)
	}
	for _, text := range []string{"bind = None\n", "cert_reqs = None\n", "chdir = None\n", "certfile = None\ncertfile = '/c.pem'\n", "certfile = None or '/c.pem'\n"} {
		filesIn(t, map[string]string{"own.py": text})
		if got := startedAs("gunicorn", nil, "-c", "own.py", "app:app"); got.code != 2 {
			t.Errorf("%q: %+v", text, got)
		}
	}
}

func TestAConfigFileThatMayReachASettingIsRefused(t *testing.T) {
	const reads = "Traefik Manager reads this file without running it"
	for text, why := range map[string]string{
		"import builtins as b\nb.exec(open('x').read())\n":                                                            "line 2: exec can set any name",
		"import builtins as b\nb.eval('1')\n":                                                                         "line 2: eval can set any name",
		"import builtins as b\nb.setattr(m, n, 1)\n":                                                                  "line 2: setattr can set any name",
		"import builtins as b\nb.globals().update(x)\n":                                                               "line 2: globals can set any name",
		"def f(): pass\nf.__globals__['cert' 'file'] = '/c.pem'\n":                                                    "line 2: __globals__ can set any name",
		"import sys as s\ns.__dict__['x'] = 1\n":                                                                      "line 2: __dict__ can set any name",
		"import sys\nsys._getframe().f_globals.update(x)\n":                                                           "line 2: f_globals can set any name",
		"import sys\nsys._getframe().f_locals.update(x)\n":                                                            "line 2: f_locals can set any name",
		"import sys as s\ns.modules[__name__].x = 1\n":                                                                "line 2: modules can set any name",
		"import builtins as b\ngetattr(b, 'exec')(x)\n":                                                               "line 2: exec can set any name",
		"import builtins as b\ngetattr(b, 'ex' + 'ec')(x)\n":                                                          "line 2: exec can set any name",
		"import sys\ngetattr(sys, 'modules')\n":                                                                       "line 2: modules can set any name",
		"import builtins as b\nx = f\"{b.exec('y')}\"\n":                                                              "line 2: a text with { } in it can set any name",
		"def on_starting(server):\n    server.cfg.set('certfile', '/c.pem')\n":                                        "line 2: certfile is named in a text",
		"def on_starting(server): server.cfg.set('certfile', '/c.pem')\n":                                             "line 1: certfile is named in a text",
		"def on_starting(server):\n    server.cfg.set(\n        'cert' 'file', '/c.pem')\n":                           "line 3: certfile is named in a text",
		"def on_starting(server):\n    server.cfg.set('\\143ertfile', '/c.pem')\n":                                    "line 2: certfile is named in a text",
		"def on_starting(server):\n    server.cfg.set('\\x63ertfile', '/c.pem')\n":                                    "line 2: certfile is named in a text",
		"def on_starting(server):\n    f\"{server.cfg.set('certfile', '/c.pem')}\"\n":                                 "line 2: a text with { } in it can set any name",
		"def on_starting(server):\n    server.cfg.settings['keyfile'].set('/k.pem')\n":                                "line 2: keyfile is named in a text",
		"names = {'certfile': '/c.pem'}\ndef on_starting(server):\n    for k in names: server.cfg.set(k, names[k])\n": "line 3: cfg.set can set any name",
		"def on_starting(server):\n    put = server.cfg.set\n":                                                        "line 2: cfg.set can set any name",
		"for name in ['ca_certs']: pass\n":                                                                            "line 1: ca_certs is named in a text",
		"x = dict([('cert_reqs', 2)])\n":                                                                              "line 1: cert_reqs is named in a text",
	} {
		filesIn(t, map[string]string{"own.py": text})
		if got := startedAs("gunicorn", nil, "-c", "own.py", "app:app"); got.code != 2 || !strings.Contains(got.text, why) || !strings.Contains(got.text, reads) {
			t.Errorf("%q: %+v", text, got)
		}
	}
	filesIn(t, map[string]string{"own.py": "def on_starting(server):\n    server.cfg.set('certfile', pick())\n"})
	if got := startedAs("gunicorn", nil, "-c", "own.py", "--certfile", "/c.pem", "--keyfile", "/k.pem", "app:app"); got.code != 99 || got.files.Cert != "/c.pem" {
		t.Errorf("with the option on the line: %+v", got)
	}
}

func TestNumbersAndNamesAreKeptApart(t *testing.T) {
	for text, want := range map[string]string{"f.__globals__": "f . __globals__", "f._x": "f . _x", "1.5e3 .5 1. 1_0.2_0j 0x_ff 1e-3 5.real": "1.5e3 .5 1. 1_0.2_0j 0x_ff 1e-3 5. real", "a.b.__c": "a . b . __c"} {
		lines, err := sourceLines(text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		if got := written(lines[0].tokens); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}

func TestALargeConfigFileIsReadInOneGo(t *testing.T) {
	if testing.Short() {
		t.Skip("reads several files of 1 MB")
	}
	fill := func(head, unit, tail string) string {
		return head + strings.Repeat(unit, (configMax-len(head)-len(tail)-len(mutual))/len(unit)) + tail + mutual
	}
	for name, text := range map[string]string{
		"short lines":      fill("", "x=1\n", ""),
		"empty names":      fill("", "a\n", ""),
		"one long line":    fill("x = [", "1,", "]\n"),
		"names in a loop":  fill("for x in (", "bind,", "): pass\n"),
		"texts in a row":   fill("x = f(", "'a' ", ")\n"),
		"texts, one name":  fill("x = f(", "'a'+", "'b')\n"),
		"signs":            fill("", "a;", "a\n"),
		"open braces":      fill("x = f('", "{", "')\n"),
		"a text of braces": fill("x = f(f'", "{a}", "')\n"),
		"brackets":         fill("x = ", "[]+", "[]\n"),
		"line ends":        fill("x = 1", "\\\n", "\n"),
	} {
		path := filepath.Join(t.TempDir(), "own.py")
		os.WriteFile(path, []byte(text), 0o644)
		began := time.Now()
		f, err := readGunicornFile(path)
		if took := time.Since(began); err != nil || f.values["certfile"].text() != "/c.pem" || took > 5*time.Second {
			t.Errorf("%s: %d bytes, %s, %v", name, len(text), took, err)
		} else {
			t.Logf("%s: %s", name, took)
		}
	}
}

func inImage(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := filesIn(t, files)
	old := imageFolder
	imageFolder = dir
	t.Cleanup(func() { imageFolder = old })
	return dir
}

func startedAs(name string, env map[string]string, args ...string) started {
	return startedBy("/usr/local/bin/"+name, env, args...)
}

const mutual = "certfile = '/c.pem'\nkeyfile = '/k.pem'\nca_certs = '/ca.pem'\ncert_reqs = 2\n"

var mutualFiles = launcher.TLSFiles{Cert: "/c.pem", Key: "/k.pem", ClientCAs: "/ca.pem", ClientAuth: tls.RequireAndVerifyClientCert}

func TestTheShippedConfigFileMayBeGone(t *testing.T) {
	dir := inImage(t, nil)
	for _, name := range []string{configName, "./" + configName, dir + "/" + configName, "file:" + dir + "/" + configName} {
		if got := startedAs("gunicorn", nil, "--config", name, "app:app"); got.code != 99 || got.files != (launcher.TLSFiles{}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	for _, name := range []string{dir + "/own.py", dir + "/sub/" + configName, "/" + configName} {
		if got := startedAs("gunicorn", nil, "--config", name, "app:app"); got.code != 2 || !strings.Contains(got.text, "no such file") || !strings.Contains(got.text, "--certfile") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAConfigFileMountedOverTheShippedOneCounts(t *testing.T) {
	dir := inImage(t, map[string]string{configName: mutual + "bind = '0.0.0.0:8443'\n"})
	for name, args := range map[string][]string{"traefik-manager": nil, "gunicorn": {"--config", dir + "/" + configName, "app:app"}} {
		got := startedAs(name, nil, args...)
		if got.code != 99 || got.files != mutualFiles || got.env[bindName] != "0.0.0.0:8443" {
			t.Errorf("%s: %+v", name, got)
		}
		if name == "traefik-manager" && (strings.Contains(got.text, "The start command") || !strings.Contains(got.text, dir+"/"+configName)) {
			t.Error(got.text)
		}
	}
	if got := startedAs("traefik-manager", map[string]string{"TM_APP_DIR": dir}); got.code != 99 || got.files != (launcher.TLSFiles{}) || got.text != "" {
		t.Errorf("a native start: %+v", got)
	}
	os.WriteFile(filepath.Join(dir, configName), []byte("certfile = pick()\n"), 0o644)
	if got := startedAs("traefik-manager", nil); got.code != 2 || !strings.Contains(got.text, "line 1") || !strings.Contains(got.text, "--certfile") {
		t.Errorf("%+v", got)
	}
}

func TestTheVariableOfGunicornCountsWithoutAStartCommand(t *testing.T) {
	const options = "--bind 0.0.0.0:8443 --certfile /c.pem --keyfile /k.pem --ca-certs /ca.pem --cert-reqs 2"
	image := inImage(t, nil)
	native := filesIn(t, map[string]string{configName: "import runpy\n"})
	for name, env := range map[string]map[string]string{
		"image":  {argsName: options},
		"native": {argsName: options, "TM_APP_DIR": native},
	} {
		got := startedAs("traefik-manager", env)
		if got.code != 99 || got.files != mutualFiles || got.env[bindName] != "0.0.0.0:8443" || !strings.Contains(got.text, argsName+" is from version 1") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := startedAs("traefik-manager", map[string]string{argsName: "--certfile"}); got.code != 2 {
		t.Errorf("a broken value: %+v", got)
	}
	if got := startedAs("traefik-manager", map[string]string{argsName: "  "}); got.code != 99 || got.files != (launcher.TLSFiles{}) || got.text != "" {
		t.Errorf("an empty value: %+v", got)
	}
	os.WriteFile(filepath.Join(image, configName), []byte(mutual+"bind = '0.0.0.0:1'\n"), 0o644)
	if got := startedAs("traefik-manager", map[string]string{argsName: "--bind 0.0.0.0:8443"}); got.code != 99 || got.files != mutualFiles || got.env[bindName] != "0.0.0.0:8443" {
		t.Errorf("with a mounted file: %+v", got)
	}
}

func TestAMountedConfigFileWithoutOurNamesIsQuiet(t *testing.T) {
	ours, err := os.ReadFile(filepath.Join("..", "..", configName))
	if err != nil {
		t.Fatal(err)
	}
	shipped := ""
	for _, c := range configCases(t) {
		if c.Name == "the shipped file" {
			shipped = c.Files["own.py"]
		}
	}
	if !strings.Contains(shipped, "def _int(") {
		t.Fatal("no shipped file")
	}
	for _, text := range []string{string(ours), shipped, "workers = 4\n", ""} {
		inImage(t, map[string]string{configName: text})
		if got := startedAs("traefik-manager", nil); got.code != 99 || got.text != "" || got.files != (launcher.TLSFiles{}) {
			t.Errorf("%.30q: %+v", text, got)
		}
		if got := startedAs("gunicorn", nil, "app:app"); got.code != 99 || got.files != (launcher.TLSFiles{}) || got.env[graceName] != "" {
			t.Errorf("%.30q: %+v", text, got)
		}
	}
	inImage(t, map[string]string{configName: strings.Replace(shipped, "return max(low", "return 1 + max(low", 1)})
	if got := startedAs("gunicorn", nil, "app:app"); got.code != 2 || !strings.Contains(got.text, "--graceful-timeout") {
		t.Errorf("another _int: %+v", got)
	}
	inImage(t, map[string]string{configName: strings.Replace(shipped, "0.0.0.0:5000", "0.0.0.0:8443", 1)})
	if got := startedAs("traefik-manager", nil); got.code != 2 || !strings.Contains(got.text, "--bind") {
		t.Errorf("another address: %+v", got)
	}
}

func TestAConfigFileNobodyCanReadStopsTheStart(t *testing.T) {
	dir := inImage(t, map[string]string{"latin.py": "certfile = '/\xe4.pem'\n", "null.py": "certfile = '/c.pem'\x00\n", "large.py": mutual + strings.Repeat("#", configMax), "closed.py": mutual,
		"compiled.pyc": "\xa7\r\r\n\x00\x00"})
	os.Chmod(filepath.Join(dir, "closed.py"), 0)
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.py"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.Symlink("nowhere", filepath.Join(dir, "link.py"))
	for _, name := range []string{"latin.py", "null.py", "large.py", "closed.py", "compiled.pyc", "pipe.py", "link.py"} {
		if name == "closed.py" && os.Getuid() == 0 {
			continue
		}
		got := startedAs("gunicorn", nil, "-c", name, "app:app")
		if got.code != 2 || !strings.Contains(got.text, filepath.Join(dir, name)) || !strings.Contains(got.text, "--certfile") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func FuzzAConfigFileNeverPanics(f *testing.F) {
	for _, c := range []string{mutual, "if x: certfile = '/a'", "x = f'{a}'\ncertfile = \"\\", "bind = [", "a\\", "\\", "'\\x4", "from", "async", "case", "del", "ssl_context", "certfile =", "certfile ="} {
		f.Add(c)
	}
	f.Fuzz(func(t *testing.T, src string) {
		text, err := plainSource([]byte(src))
		if err != nil {
			return
		}
		lines, err := sourceLines(text)
		if err != nil {
			return
		}
		g := gunicornFile{values: map[string]fileValue{}, wrong: map[string]sourceError{}}
		for _, l := range lines {
			if g.look(l, true) != nil {
				return
			}
		}
	})
}
