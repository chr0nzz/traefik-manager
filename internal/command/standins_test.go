package command

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

func TestHashPrintsOnlyTheHash(t *testing.T) {
	typed := func(answers ...string) func(string) (string, error) {
		return func(string) (string, error) {
			if len(answers) == 0 {
				return "", errAborted
			}
			a := answers[0]
			answers = answers[1:]
			return a, nil
		}
	}
	for name, c := range map[string]struct {
		stdin string
		ask   func(string) (string, error)
		args  []string
		want  string
	}{
		"stdin":               {good + "\n", nil, []string{"--stdin"}, good},
		"first line only":     {"\ufeff" + good + "\r\nmore\n", nil, []string{"--stdin"}, good},
		"exactly the limit":   {strings.Repeat("a", 72), nil, []string{"--stdin"}, strings.Repeat("a", 72)},
		"typed":               {"", typed(good, good), nil, good},
		"typed again":         {"", typed(good, "other-password", "third-password", "third-password"), nil, "third-password"},
		"admin password set":  {good, nil, []string{"--stdin"}, good},
		"with spaces at ends": {" " + good + " \n", nil, []string{"--stdin"}, " " + good + " "},
	} {
		got := with(map[string]string{"ADMIN_PASSWORD": "x"}, strings.NewReader(c.stdin), c.ask, append([]string{"traefik-manager", "hash-password"}, c.args...)...)
		line, rest, _ := strings.Cut(got.out, "\n")
		if got.code != 0 || rest != "" || !hash.MatchString(line) || len(line) != 60 || bcrypt.CompareHashAndPassword([]byte(line), []byte(c.want)) != nil {
			t.Errorf("%s: %+v", name, got)
		}
		if strings.Contains(got.err, "password\n") || strings.Contains(got.err, good) {
			t.Errorf("%s: the password is shown: %q", name, got.err)
		}
	}
}

func TestHashRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		stdin, want string
		args        []string
		code        int
	}{
		"argument":               {"", "takes no password", []string{"hidden-secret-1"}, 2},
		"option":                 {"", "takes no password", []string{"--password", "hidden-secret-1"}, 2},
		"option with =":          {"", "takes no password", []string{"--password=hidden-secret-1"}, 2},
		"argument, stdin":        {good, "takes no password", []string{"--stdin", "hidden-secret-1"}, 2},
		"short":                  {"short\n", tooShort, []string{"--stdin"}, 1},
		"empty":                  {"", "must not be empty", []string{"--stdin"}, 1},
		"long":                   {strings.Repeat("a", 73), tooLong, []string{"--stdin"}, 1},
		"long in bytes":          {strings.Repeat("é", 40), tooLong, []string{"--stdin"}, 1},
		"not text":               {"pass\xffword", notText, []string{"--stdin"}, 1},
		"endless":                {strings.Repeat("a", maxLine+10), tooLong, []string{"--stdin"}, 1},
		"nobody at the terminal": {"", "Aborted!", nil, 1},
	} {
		got := with(nil, strings.NewReader(c.stdin), func(string) (string, error) { return "", errAborted }, append([]string{"traefik-manager", "hash-password"}, c.args...)...)
		if got.code != c.code || got.out != "" || !strings.Contains(got.err, c.want) || strings.Contains(got.err, "hidden-secret-1") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := with(nil, nil, func(string) (string, error) { return "", errNoTerminal }, "traefik-manager", "hash-password"); got.code != 1 || !strings.Contains(got.err, "--stdin") {
		t.Errorf("%+v", got)
	}
	if got := with(nil, nil, nil, "traefik-manager", "hash-password", "--help"); got.code != 0 || !strings.Contains(got.out, "--stdin") {
		t.Errorf("%+v", got)
	}
}

func TestOldPythonNamesNameTheNewCommand(t *testing.T) {
	for _, name := range []string{"python", "/usr/local/bin/python3"} {
		got := with(nil, nil, nil, name, "-c", "import bcrypt; print(bcrypt.hashpw(b'yournewpassword', bcrypt.gensalt()).decode())")
		if got.code != 1 || got.out != "" || !strings.Contains(got.err, "'traefik-manager hash-password'") || strings.Contains(got.err, "yournewpassword") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

type started struct {
	code  int
	env   map[string]string
	text  string
	files launcher.TLSFiles
	users []string
}

func startedWith(more map[string]string, args ...string) started {
	return startedBy("/usr/local/bin/gunicorn", more, args...)
}

func startedBy(program string, more map[string]string, args ...string) started {
	var errs bytes.Buffer
	got := started{env: map[string]string{"GUNICORN_BIND": "0.0.0.0:5000"}}
	maps.Copy(got.env, more)
	c := &Command{Args: append([]string{program}, args...), Stdout: &errs, Stderr: &errs,
		Serve:  func(files launcher.TLSFiles) int { got.files = files; return 99 },
		Lookup: func(k string) (string, bool) { v, ok := got.env[k]; return v, ok },
		Become: func(user, group string, withGroups bool) error {
			got.users = append(got.users, fmt.Sprint(user, ":", group, " ", withGroups))
			if user == "nobody-here" {
				return errors.New("no user")
			}
			return nil
		},
		Setenv: func(k, v string) error {
			if strings.Contains(k, "\x00") {
				return errors.New("invalid argument")
			}
			got.env[k] = v
			return nil
		}}
	got.code, got.text = c.Run(), errs.String()
	return got
}

func TestTheOldStartCommandStartsTheProgram(t *testing.T) {
	const stays = "0.0.0.0:5000"
	for line, want := range map[string]map[string]string{
		"--config /app/gunicorn.conf.py app:app": {"GUNICORN_BIND": stays},
		"-c file:/app/gunicorn.conf.py app:app":  {"GUNICORN_BIND": stays},
		"app:app":                                {"GUNICORN_BIND": stays},
		"":                                       {"GUNICORN_BIND": stays},
		"--bind 0.0.0.0:5000 --workers 1 --log-level info app:app":               {"GUNICORN_BIND": stays},
		"--bind 0.0.0.0:8080 --workers 2 --threads 4 --timeout 120 app:app":      {"GUNICORN_BIND": "0.0.0.0:8080"},
		"-b 0.0.0.0:8080 -w 2 -k gthread app:app":                                {"GUNICORN_BIND": "0.0.0.0:8080"},
		"-b0.0.0.0:8080 -w2 app:app":                                             {"GUNICORN_BIND": "0.0.0.0:8080"},
		"--bind=unix:/run/tm.sock app:app":                                       {"GUNICORN_BIND": "unix:/run/tm.sock"},
		"app:app --bind=[::]:5000 --bind=127.0.0.1:1":                            {"GUNICORN_BIND": "[::]:5000"},
		"--graceful-timeout 60 -e BASE_PATH=/tm --env=A=b=c --user 1000 app:app": {"GUNICORN_BIND": stays, "GUNICORN_GRACEFUL_TIMEOUT": "60", "BASE_PATH": "/tm", "A": "b=c"},
		"--unknown --reload --access-logfile - --preload app:app":                {"GUNICORN_BIND": stays},
	} {
		got := startedWith(nil, strings.Fields(line)...)
		if got.code != 99 || !maps.Equal(got.env, want) || got.files != (launcher.TLSFiles{}) {
			t.Errorf("%s: %+v", line, got)
		}
		if strings.Count(got.text, "is not needed since version 2. Remove 'command:' from the compose file") != 1 {
			t.Errorf("%s: %s", line, got.text)
		}
		if strings.Contains(line, "--user") != (len(got.users) == 1 && got.users[0] == "1000: false") || strings.Contains(line, "127.0.0.1:1") != strings.Contains(got.text, "first address") {
			t.Errorf("%s: %v %s", line, got.users, got.text)
		}
	}
	if got := startedWith(map[string]string{"TM_APP_DIR": "/opt/traefik-manager"}, "app:app"); strings.Contains(got.text, "compose") || !strings.Contains(got.text, "docs/linux.md") {
		t.Errorf("%+v", got)
	}
}

func TestTheOptionsInTheEnvironmentCount(t *testing.T) {
	for _, c := range []struct {
		line, raw, bind string
		cert            string
	}{
		{"app:app", "--bind 127.0.0.1:8080 --workers 3", "127.0.0.1:8080", ""},
		{"--bind 0.0.0.0:1 app:app", "--bind=127.0.0.1:8080", "0.0.0.0:1", ""},
		{"app:app", `--certfile "/etc/my certs/c.pem" --keyfile '/k.pem'`, "0.0.0.0:5000", "/etc/my certs/c.pem"},
		{"--certfile /own.pem app:app", `--certfile /c\ d.pem`, "0.0.0.0:5000", "/own.pem"},
		{"app:app", "  ", "0.0.0.0:5000", ""},
	} {
		got := startedWith(map[string]string{argsName: c.raw}, strings.Fields(c.line)...)
		if got.code != 99 || got.env[bindName] != c.bind || got.files.Cert != c.cert || strings.TrimSpace(got.env[argsName]) != "" {
			t.Errorf("%s with %s: %+v", c.line, c.raw, got)
		}
	}
	for _, raw := range []string{`--bind "127.0.0.1:1`, `--bind`, `--bind 127.0.0.1:1 \`} {
		if got := startedWith(map[string]string{argsName: raw}, "app:app"); got.code != 2 || !strings.Contains(got.text, argsName) {
			t.Errorf("%s: %+v", raw, got)
		}
	}
}

func TestWordsAreSplitLikeAShellDoes(t *testing.T) {
	for in, want := range map[string]string{"a  b": "a|b", `a\ b c`: "a b|c", `"a \" b" 'c \d'`: `a " b|c \d`, `"a\b" ""`: `a\b|`, "$(id) `id`;x": "$(id)|`id`;x"} {
		got, err := words(in)
		if err != nil || strings.Join(got, "|") != want {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}

func TestTheOldStartCommandServesHTTPS(t *testing.T) {
	here, _ := os.Getwd()
	for line, want := range map[string]launcher.TLSFiles{
		"--certfile /c.pem --keyfile /k.pem app:app":                                {Cert: "/c.pem", Key: "/k.pem"},
		"--certfile=/c.pem app:app":                                                 {Cert: "/c.pem"},
		"--certf /c.pem --key /k.pem app:app":                                       {Cert: "/c.pem", Key: "/k.pem"},
		"--certfile c.pem --keyfile k.pem app:app":                                  {Cert: here + "/c.pem", Key: here + "/k.pem"},
		"--chdir /srv --certfile c.pem --keyfile ../k.pem app:app":                  {Cert: "/srv/c.pem", Key: "/k.pem"},
		"--certfile /c.pem --keyfile /k.pem --ca-certs /ca.pem app:app":             {Cert: "/c.pem", Key: "/k.pem", ClientCAs: "/ca.pem"},
		"--certfile /c.pem --keyfile /k.pem --ca-certs /ca.pem --cert-reqs 1":       {Cert: "/c.pem", Key: "/k.pem", ClientCAs: "/ca.pem", ClientAuth: tls.VerifyClientCertIfGiven},
		"--certfile /c.pem --keyfile /k.pem --ca-certs /ca.pem --cert-reqs=2":       {Cert: "/c.pem", Key: "/k.pem", ClientCAs: "/ca.pem", ClientAuth: tls.RequireAndVerifyClientCert},
		"--certfile /c.pem --keyfile /k.pem --ssl-version 2 --ciphers HIGH app:app": {Cert: "/c.pem", Key: "/k.pem"},
	} {
		got := startedWith(nil, strings.Fields(line)...)
		if got.code != 99 || got.files != want || strings.Contains(line, "--ciphers") != strings.Contains(got.text, "--ciphers are ignored") {
			t.Errorf("%s: %+v", line, got)
		}
	}
}

func TestTheOldStartCommandRefusesWhatItCannotDo(t *testing.T) {
	for line, want := range map[string]string{
		"--keyfile=/k.pem app:app":                                  "--keyfile needs --certfile",
		"--ca-certs /ca.pem app:app":                                "need --certfile",
		"--cert-reqs 2 app:app":                                     "need --certfile",
		"--certfile /c.pem --cert-reqs 2 app:app":                   "needs --ca-certs",
		"--certfile /c.pem --ca-certs /a --cert-reqs CERT_REQUIRED": "must be 0, 1 or 2",
		"--certfile /c.pem --ca-certs /a --cert-reqs 3":             "must be 0, 1 or 2",
		"other:app":                  "This is not gunicorn",
		"mysite.wsgi":                "This is not gunicorn",
		"app:app --bind":             "--bind needs a value",
		"-e BASE_PATH app:app":       "NAME=value",
		"--user nobody-here app:app": "no user",
	} {
		if got := startedWith(nil, strings.Fields(line)...); got.code != 2 || !strings.Contains(got.text, want) {
			t.Errorf("%s: %d %s", line, got.code, got.text)
		}
	}
}

func TestIdentities(t *testing.T) {
	root, err := findIdentity("root", "", false)
	if err != nil || root.uid != 0 || root.gid != os.Getgid() || root.groups != nil {
		t.Errorf("%+v %v", root, err)
	}
	if id, err := findIdentity("4242", "4343", true); err != nil || id.uid != 4242 || id.gid != 4343 || id.groups != nil {
		t.Errorf("%+v %v", id, err)
	}
	for _, c := range [][2]string{{"nobody-here", ""}, {"", "nobody-here"}, {"-5", ""}, {"root;id", ""}} {
		if _, err := findIdentity(c[0], c[1], false); err == nil {
			t.Errorf("%v is accepted", c)
		}
	}
	if err := become(fmt.Sprint(os.Getuid()), fmt.Sprint(os.Getgid()), false); err != nil {
		t.Error(err)
	}
	if os.Getuid() != 0 && become("4242", "", false) == nil {
		t.Error("a plain user became another one")
	}
}

func TestAStartAsRootDropsToTheOldUser(t *testing.T) {
	if os.Getenv("TM_TEST_BECOME") != "" {
		if err := become("4242", "4343", false); err != nil {
			t.Fatal(err)
		}
		groups, _ := os.Getgroups()
		fmt.Printf("now %d %d %v\n", os.Getuid(), os.Getgid(), groups)
		if syscall.Setuid(0) == nil {
			t.Error("could become root again")
		}
		return
	}
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	run := exec.Command(os.Args[0], "-test.run=^TestAStartAsRootDropsToTheOldUser$", "-test.v")
	run.Env = append(os.Environ(), "TM_TEST_BECOME=1")
	if out, err := run.CombinedOutput(); err != nil || !strings.Contains(string(out), "now 4242 4343 [4343]") {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestVersion(t *testing.T) {
	if got := with(nil, nil, nil, "traefik-manager", "--version"); got.code != 0 || got.out != version.App+"\n" || got.err != "" {
		t.Errorf("%+v", got)
	}
}
