package notify

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

var oldForms = []struct{ name, src, msg, ts string }{
	{"block", "- id: 1\n  at: 5\n  ts: '2026-08-01 10:00:00'\n  type: info\n  msg: plain old\n", "plain old", "2026-08-01 10:00:00"},
	{"flow", "- {id: 2, at: 6, ts: '2026-08-01 10:00:01', type: info, msg: flow old}\n", "flow old", "2026-08-01 10:00:01"},
	{"items", "items:\n- {msg: in a map, ts: '2026-08-01 10:00:01'}\n", "in a map", "2026-08-01 10:00:01"},
	{"quoted by #371", "- \"at\": 1\n  \"msg\": \"a\\Nb\\Lc\"\n  \"ts\": \"2026-08-01 10:00:01\"\n", "a\u0085b\u2028c", "2026-08-01 10:00:01"},
	{"lone surrogate", "- {msg: \"a\\ud800b\", ts: x}\n", "a\ufffdb", "x"},
	{"surrogate pair", "- {msg: \"\\ud83d\\ude00\", ts: x}\n", "\U0001F600", "x"},
	{"binary", "- {msg: !!binary aGVsbG8=, ts: x}\n", "hello", "x"},
	{"unquoted date", "- {msg: 2026-08-01, ts: 2026-08-01 10:00:00}\n", "2026-08-01", "2026-08-01 10:00:00"},
	{"starts with a colon", "- {category: config, msg: :x is down, ts: x}\n", ":x is down", "x"},
	{"tag and directive", "%YAML 1.2\n---\n- {msg: !!str 5, ts: x}\n", "5", "x"},
	{"line separator", "- {msg: a\u2028b, ts: x}\n", "a\u2028b", "x"},
	{"duplicate key", "- {msg: first, msg: second, ts: x}\n", "second", "x"},
	{"hand edit", "[\n  {\n    \"msg\": \"x\"\n    ts: y\n  }\n]\n", "x", "y"},
}

func TestOldNotificationsAreStoredAsJSONOnce(t *testing.T) {
	for _, c := range oldForms {
		t.Run(c.name, func(t *testing.T) {
			st := unreadableStore(t, c.src)
			os.Chmod(st.Path, 0o640)
			check := func(step string, want int) {
				t.Helper()
				l := st.List()
				if len(l) != want {
					t.Fatalf("%s: %d entries", step, len(l))
				}
				old := l[len(l)-1]
				if get(old, "msg") != c.msg || get(old, "ts") != c.ts {
					t.Fatalf("%s: %v", step, old)
				}
			}
			check("before", 1)
			if b, _ := os.ReadFile(st.Path); string(b) != c.src {
				t.Fatal("reading changed the file")
			}
			if err := st.Convert(); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(st.Path)
			if !json.Valid(b) {
				t.Fatalf("not JSON: %s", b)
			}
			check("converted", 1)
			bak := st.Path + ownfile.BackupSuffix
			if kept, _ := os.ReadFile(bak); string(kept) != c.src {
				t.Fatalf("backup holds %q", kept)
			}
			for _, p := range []string{st.Path, bak} {
				if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o640 {
					t.Fatalf("%s has mode %o", p, fi.Mode().Perm())
				}
			}
			if err := st.Convert(); err != nil {
				t.Fatal(err)
			}
			if again, _ := os.ReadFile(st.Path); string(again) != string(b) {
				t.Fatal("a second start changed the file")
			}
			if !st.Add("info", Plain("next"), "config", false) {
				t.Fatal("add refused")
			}
			check("after an add", 2)
			if m, _ := filepath.Glob(st.Path + "*"); len(m) != 4 {
				t.Fatalf("files %v", m)
			}
		})
	}
}

func TestSecurityNotificationReachesTheWebhookFromEveryOldForm(t *testing.T) {
	for _, c := range append(oldForms, struct{ name, src, msg, ts string }{"broken", "- {a: [\n", "", ""}) {
		t.Run(c.name, func(t *testing.T) {
			st := unreadableStore(t, c.src)
			dir := filepath.Dir(st.Path)
			manager := filepath.Join(dir, "manager.yml")
			os.WriteFile(manager, []byte("notification_channels:\n- {id: c1, kind: generic, name: hook, url: 'https://hook.example/x', enabled: true}\n"), 0o600)
			st.Settings = &settings.Store{Path: manager, Env: func(string) (string, bool) { return "", false }}
			st.Catalogs = i18n.Load(dir)
			got := &capture{}
			st.Sender = &Sender{Client: &http.Client{Transport: got}}
			st.Async = func(f func()) { f() }
			if !st.Add("warning", Plain("Every other session was signed out"), "security", true) {
				t.Fatal("not stored")
			}
			if len(got.sent) != 1 || !strings.Contains(got.sent[0].Body, "signed out") {
				t.Fatalf("sent %v", got.sent)
			}
		})
	}
}

func v1Python(t *testing.T) string {
	t.Helper()
	set := os.Getenv("TM_PYTHON")
	for _, c := range []string{set, "python3", filepath.Join(os.Getenv("HOME"), ".venvs/traefik-manager/bin/python")} {
		if p, err := exec.LookPath(c); err == nil && exec.Command(p, "-c", "import ruamel.yaml, flask_babel").Run() == nil {
			return p
		}
		if c != "" && c == set {
			t.Fatalf("TM_PYTHON=%s cannot run v1", c)
		}
	}
	t.Skip("no Python with the v1 requirements (set TM_PYTHON)")
	return ""
}

func TestV1ReadsTheConvertedFileAfterARollback(t *testing.T) {
	py := v1Python(t)
	hostile := []string{"? x", ": x", ":x: y", "- x", "# x", "{x", "*x", "a\u0085b", "\u2028", "\ufeffx", "\x7f\x00\x1b", "\U0001F389 \u5b57", "\"q\" 'q' \\", "null", "2026-12-22", strings.Repeat("w ", 4000) + "end"}
	src := "- {id: 1, at: 5, ts: 2026-08-01 10:00:00, type: info, msg: :old, category: config}\n"
	st := unreadableStore(t, src)
	if err := st.Convert(); err != nil {
		t.Fatal(err)
	}
	for _, m := range hostile {
		if !st.Add("info", Translated(&i18n.Spec{ID: "Route %(name)s deleted", Params: []i18n.Param{{Key: "name", Value: m}}}), "config", false) {
			t.Fatalf("%q not stored", m)
		}
	}
	want := st.List()
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(py, append([]string{"-I", filepath.Join("testdata", "rollback.py"), st.Path}, args...)...).Output()
		if err != nil {
			t.Fatalf("v1: %v %s", err, out)
		}
		return string(out)
	}
	same := func(raw string) {
		t.Helper()
		d, err := ownfile.Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		list := make([]any, len(want))
		for i, e := range want {
			list[i] = e
		}
		a, _ := ownfile.Marshal(d.Value)
		b, _ := ownfile.Marshal(list)
		if string(a) != string(b) {
			t.Fatalf("v1 reads\n%s\nwant\n%s", a, b)
		}
	}
	same(run("--add"))
	if b, _ := os.ReadFile(st.Path); json.Valid(b) {
		t.Fatal("v1 did not write its own form")
	}
	if err := st.Convert(); err != nil {
		t.Fatal(err)
	}
	after := st.List()
	if len(after) != len(want)+1 || get(after[0], "msg") != "written by v1 : ? x" {
		t.Fatalf("after the second upgrade: %v", after[0])
	}
	want = after
	same(run())
	if b, _ := os.ReadFile(st.Path + ownfile.BackupSuffix); string(b) != src {
		t.Fatalf("the first backup is gone: %q", b)
	}
	if k := kept(t, st); len(k) != 0 {
		t.Fatalf("set aside: %v", k)
	}
}
