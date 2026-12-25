package ownfile

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func compactOf(t *testing.T, v any) string {
	t.Helper()
	s, err := compact(v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestParseForms(t *testing.T) {
	for _, c := range []struct {
		in, want string
		form     Form
		dup      bool
	}{
		{"{\"a\": 1}", `{"a": 1}`, JSON, false},
		{"\ufeff{\"a\": 1}\r\n", `{"a": 1}`, JSON, false},
		{"[]", `[]`, JSON, false},
		{"{\"a\": 1, \"a\": 2}", `{"a": 2}`, JSON, true},
		{"{\"a\": \"\\ud800\", \"b\": \"\\ud83d\\ude00\"}", "{\"a\": \"\\ufffd\",\"b\": \"\U0001F600\"}", JSON, false},
		{"{\"a\": 1e999, \"b\": 1.0, \"c\": 12345678901234567890}", `{"a": 1e999,"b": 1.0,"c": 12345678901234567890}`, JSON, false},
		{"", "null", Blank, false},
		{" \n\t\n", "null", Blank, false},
		{"# only a comment\n", "null", Blank, false},
		{"---\n", "null", Blank, false},
		{"null\n", "null", YAML, false},
		{"a: 1\n", `{"a": 1}`, YAML, false},
		{"a: 1\n---\nb: 2\na: 3\n", `{"a": 3,"b": 2}`, YAML, true},
		{"{\"a\": 1,}", `{"a": 1}`, YAML, false},
		{"a: 2026-12-22 24:00:00\nb: 2026-12-22 23:59:60\n", `{"a": "2026-12-22 24:00:00","b": "2026-12-22 23:59:60"}`, YAML, false},
		{"a: " + strings.Repeat("9", 4301), `{"a": "` + strings.Repeat("9", 4301) + `"}`, YAML, false},
		{"{\n  \"a\": 1,\n  b: two words,\n  \"c\": 3\n}\n", `{"a": 1,"b": "two words","c": 3}`, YAML, false},
		{"{\n  \"a\": 1\n  b: two words\n  \"c\": 3\n}\n", `{"a": 1,"b": "two words","c": 3}`, Edited, false},
		{"{\n  \"a\": \"x, y\"\n  b: it's # note, here\n  \"c\": [1\n   2]\n}\n", `{"a": "x, y","b": "it's","c": [1,2]}`, Edited, false},
		{"{\n  \"a\": 1,\n  \"b\": 2\n}\na: 3\n", `{"a": 3,"b": 2}`, Edited, true},
		{"{\n  \"a\": 1,\n}\nb: |\n  text\nc: {d: 1}\n", `{"a": 1,"b": "text\n","c": {"d": 1}}`, Edited, true},
		{"{\n  \"a\": \"}\",\n  \"b\": \"\\\"}\"\n}\n\n# mine\na: x\n", `{"a": "x","b": "\"}"}`, Edited, true},
		{"{\"a\": 1}\n# mine\n", `{"a": 1}`, YAML, false},
		{"{\n  \"a\": 1,\n  a: 2\n}\n", `{"a": 2}`, YAML, true},
		{"{'a': 'it''s'\n b: 1}\nc: 2", `{"a": "it's","b": 1,"c": 2}`, Edited, true},
	} {
		d, err := Parse([]byte(c.in))
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := compactOf(t, d.Value); got != c.want || d.Form != c.form || d.Duplicates != c.dup {
			t.Errorf("%q: %s form %d dup %v, want %s form %d dup %v", c.in, got, d.Form, d.Duplicates, c.want, c.form, c.dup)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, in := range []string{"\xff\xfea", "a: \xff\n", "{\"a\": 1", "{\"a\": \"b", "{\"a\": 1}\n- x\n", "[1, 2]\na: 1\n", "{\"a\": 1} }", "a: [\n",
		"a: &x [*x]\n", "a: *gone\n", "{\"a\": \x01}", "- a\n---\nb: 1\n", "{\"a\": 1}\nb: [\n", "a: \"\n", "<<: 5\na: 1\n"} {
		if d, err := Parse([]byte(in)); err == nil {
			t.Errorf("%q was read as %s", in, compactOf(t, d.Value))
		}
	}
}

func sample() yamlrt.Map {
	return yamlrt.Map{
		{Key: "auth_enabled", Value: true}, {Key: "password_hash", Value: "$2b$12$ab/c.d"}, {Key: "traefik_api_url", Value: "http://traefik:8080"},
		{Key: "domains", Value: []any{"a.test", "b.test"}}, {Key: "keys", Value: []any{yamlrt.Map{{Key: "name", Value: "k: 1, }"}, {Key: "n", Value: int64(5)}}}},
		{Key: "empty", Value: yamlrt.Map{}}, {Key: "none", Value: nil}, {Key: "last", Value: "x\"y'z # {"},
	}
}

func without(m yamlrt.Map, key string) yamlrt.Map {
	var out yamlrt.Map
	for _, it := range m {
		if it.Key != key {
			out = append(out, it)
		}
	}
	return out
}

func TestHandEditsKeepEverythingElse(t *testing.T) {
	m := sample()
	body, err := Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(body), "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "  \"") {
			continue
		}
		key := strings.Split(line, "\"")[1]
		if !strings.HasSuffix(line, "[\n") {
			cut := strings.Join(lines[:i], "") + strings.Join(lines[i+1:], "")
			d, err := Parse([]byte(cut))
			if err != nil || compactOf(t, d.Value) != compactOf(t, without(m, key)) {
				t.Errorf("without %s: %v %v", key, d.Value, err)
			}
		}
		for _, added := range []string{"  added: yes sir\n", "  added: yes sir,\n", "added: yes sir\n", "  \"added\": \"yes sir\"\n", "  added: 'yes sir' # why\n"} {
			d, err := Parse([]byte(strings.Join(lines[:i], "") + added + strings.Join(lines[i:], "")))
			if err != nil {
				t.Errorf("%q before %s: %v", added, key, err)
				continue
			}
			got := d.Value.(yamlrt.Map)
			if v, _ := got.Get("added"); v != "yes sir" || compactOf(t, without(got, "added")) != compactOf(t, m) {
				t.Errorf("%q before %s: %v", added, key, got)
			}
		}
	}
	for _, added := range []string{"auth_enabled: false\n", "\nauth_enabled: false", "# off\nauth_enabled: false # for now\n"} {
		d, err := Parse(append(append([]byte{}, body...), added...))
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := d.Value.(yamlrt.Map).Get("auth_enabled"); v != false {
			t.Errorf("%q: auth_enabled %v", added, v)
		}
	}
}

func TestReadingIsBounded(t *testing.T) {
	var bomb strings.Builder
	bomb.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 12; i++ {
		fmt.Fprintf(&bomb, "a%d: &a%d [%s*a%d]\n", i, i, strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 9), i-1)
	}
	var merges strings.Builder
	merges.WriteString("m0: &m0 {k0: 1}\n")
	for i := 1; i < 6000; i++ {
		fmt.Fprintf(&merges, "m%d: &m%d {<<: *m%d, k%d: 1}\n", i, i, i-1, i)
	}
	start := time.Now()
	for name, in := range map[string]string{"alias bomb": bomb.String(), "merge chain": merges.String(), "deep flow": strings.Repeat("[", 200000),
		"deep block": strings.Repeat("- ", 200000) + "a", "deep json": strings.Repeat("[", 200000) + strings.Repeat("]", 200000), "deep map": strings.Repeat("{a: ", 200000),
		"many values": "[" + strings.Repeat("a,", maxNodes) + "]", "many json values": "[" + strings.Repeat("0,", maxNodes) + "0]"} {
		if _, err := Parse([]byte(in)); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("took %v", d)
	}
	deep := any(int64(1))
	for range maxDepth + 5 {
		deep = []any{deep}
	}
	if _, err := Marshal(deep); err == nil {
		t.Error("wrote a value nested too deep")
	}
	if _, _, err := parseJSON(strings.Repeat("[", maxDepth+5) + strings.Repeat("]", maxDepth+5)); err == nil {
		t.Error("read JSON nested too deep")
	}
	if _, err := Marshal(struct{}{}); err == nil {
		t.Error("wrote an unknown type")
	}
}

func target(t *testing.T, content string, mode os.FileMode) (File, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	f := File{Path: filepath.Join(t.TempDir(), "state.yml"), Info: log.New(logs, "", 0)}
	if content != "-" {
		if err := os.WriteFile(f.Path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(f.Path, mode); err != nil {
			t.Fatal(err)
		}
	}
	return f, logs
}

func fileIs(t *testing.T, path, want string, mode os.FileMode) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Fatalf("%s holds %q %v, want %q", path, b, err, want)
	}
	if st, _ := os.Lstat(path); st.Mode().Perm() != mode {
		t.Fatalf("%s has mode %o, want %o", path, st.Mode().Perm(), mode)
	}
}

func names(t *testing.T, f File) []string {
	t.Helper()
	list, err := os.ReadDir(filepath.Dir(f.Path))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		out = append(out, e.Name())
	}
	return out
}

func TestConvertKeepsEveryOldFile(t *testing.T) {
	const old, stored = "a: 1 # mine\nb: [x]\n", "{\n  \"a\": 1,\n  \"b\": [\n    \"x\"\n  ]\n}\n"
	for _, c := range []struct {
		private          bool
		mode, now, saved os.FileMode
	}{{false, 0o640, 0o640, 0o640}, {false, 0o644, 0o644, 0o644}, {true, 0o600, 0o600, 0o600}, {true, 0o644, 0o600, 0o600}} {
		f, logs := target(t, old, c.mode)
		f.Private = c.private
		if done, err := f.Convert(); !done || err != nil {
			t.Fatalf("convert: %v %v", done, err)
		}
		fileIs(t, f.Path, stored, c.now)
		fileIs(t, f.Path+BackupSuffix, old, c.saved)
		if !strings.Contains(logs.String(), BackupSuffix) || strings.Contains(logs.String(), "mine") {
			t.Fatalf("log %q", logs)
		}
		if done, err := f.Convert(); done || err != nil {
			t.Fatalf("second convert: %v %v", done, err)
		}
		for _, again := range []string{"a: 2\n", "a: 3\n", "a: 2\n", old} {
			os.WriteFile(f.Path, []byte(again), 0o600)
			if done, err := f.Convert(); !done || err != nil {
				t.Fatalf("convert after a rollback: %v %v", done, err)
			}
		}
		fileIs(t, f.Path+BackupSuffix, old, c.saved)
		fileIs(t, f.Path+BackupSuffix+"-1", "a: 2\n", c.now&0o777)
		fileIs(t, f.Path+BackupSuffix+"-2", "a: 3\n", c.now&0o777)
		if n := names(t, f); len(n) != 4 {
			t.Fatalf("files %v", n)
		}
	}
}

func TestConvertLeavesJSONBlankAndMissingFiles(t *testing.T) {
	for _, content := range []string{"{\"a\":1}", "[]", "", "# none\n", "-"} {
		f, _ := target(t, content, 0o644)
		if done, err := f.Convert(); done || err != nil {
			t.Fatalf("%q: %v %v", content, done, err)
		}
		if content != "-" {
			fileIs(t, f.Path, content, 0o644)
		}
		if err := f.Write(yamlrt.Map{}); err != nil {
			t.Fatal(err)
		}
		if n := names(t, f); len(n) != 1 {
			t.Fatalf("%q: files %v", content, n)
		}
	}
}

func TestWriteNeverReplacesAFileItCannotRead(t *testing.T) {
	for _, content := range []string{"a: [\n", "\xff", "{\"a\": 1"} {
		f, _ := target(t, content, 0o644)
		var unread *UnreadableError
		if _, err := f.Read(); !errors.As(err, &unread) {
			t.Fatalf("%q: read %v", content, err)
		}
		if err := f.Write(yamlrt.Map{}); !errors.As(err, &unread) {
			t.Fatalf("%q: write %v", content, err)
		}
		if _, err := f.Convert(); !errors.As(err, &unread) {
			t.Fatalf("%q: convert %v", content, err)
		}
		fileIs(t, f.Path, content, 0o644)
		if n := names(t, f); len(n) != 1 {
			t.Fatalf("%q: files %v", content, n)
		}
	}
	f, _ := target(t, "-", 0)
	if err := os.Mkdir(f.Path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(yamlrt.Map{}); err == nil {
		t.Fatal("wrote over a folder")
	}
}

func TestBackupNameTaken(t *testing.T) {
	const old = "a: 1\n"
	f, _ := target(t, old, 0o644)
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep"), 0o644)
	if err := os.Symlink(victim, f.Path+BackupSuffix); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(victim), "gone"), f.Path+BackupSuffix+"-1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.Path+BackupSuffix+"-2", 0o755); err != nil {
		t.Fatal(err)
	}
	if done, err := f.Convert(); !done || err != nil {
		t.Fatalf("%v %v", done, err)
	}
	fileIs(t, victim, "keep", 0o644)
	fileIs(t, f.Path+BackupSuffix+"-3", old, 0o644)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(victim), "gone")); err == nil {
		t.Fatal("wrote through a dangling link")
	}
}

func TestNoBackupNoConversion(t *testing.T) {
	f, _ := target(t, "a: 1\n", 0o644)
	for n := range 100 {
		name := f.Path + BackupSuffix
		if n > 0 {
			name = fmt.Sprintf("%s-%d", name, n)
		}
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Convert(); err == nil {
		t.Fatal("converted without a backup")
	}
	fileIs(t, f.Path, "a: 1\n", 0o644)
}
