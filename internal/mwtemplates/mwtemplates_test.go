package mwtemplates

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
)

const goodFile = "templates:\n- {id: a, name: one, yaml: 'x: 1'}\n- {id: b, name: two, yaml: 'y: 2'}\n"

func bench(t *testing.T, content string) (Store, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	s := Store{Path: filepath.Join(t.TempDir(), "templates.yml"), Info: log.New(logs, "", 0), Warn: log.New(logs, "", 0)}
	if content != "" {
		if err := os.WriteFile(s.Path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return s, logs
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func names(s Store) string {
	var out []string
	for _, x := range s.List() {
		out = append(out, x.Name)
	}
	return strings.Join(out, ",")
}

func beside(t *testing.T, s Store) []string {
	t.Helper()
	list, _ := os.ReadDir(filepath.Dir(s.Path))
	var out []string
	for _, e := range list {
		if n := e.Name(); n != "templates.yml" && n != "templates.yml.lock" {
			out = append(out, n)
		}
	}
	return out
}

func TestEveryV1FormReadsTheSame(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "v1.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var cases [][3]any
	if err := json.NewDecoder(zr).Decode(&cases); err != nil {
		t.Fatal(err)
	}
	s, _ := bench(t, "")
	full, refused, more := 0, 0, 0
	for _, c := range cases {
		src := c[0].(string)
		want := ""
		list, v1Reads := c[1].([]any)
		for _, e := range list {
			want += fmt.Sprintf("%q\n", e)
		}
		show := func() string {
			got := ""
			for _, x := range s.List() {
				got += fmt.Sprintf("%q\n", []any{x.ID, x.Name, x.YAML})
			}
			return got
		}
		os.Remove(s.Path + ".before-json")
		os.WriteFile(s.Path, []byte(src), 0o600)
		got := show()
		if !v1Reads && got != "" {
			want = got
			more++
		}
		if got != want {
			t.Errorf("%q:\n got %s\nwant %s", src, got, want)
			continue
		}
		err := s.Convert()
		if err != nil {
			refused++
			if want != "" || read(t, s.Path) != src {
				t.Errorf("%q: %v", src, err)
			}
			continue
		}
		if want == "" {
			continue
		}
		full++
		if got := show(); got != want {
			t.Errorf("%q after the conversion:\n got %s\nwant %s", src, got, want)
		}
		if stored, _ := c[2].(string); v1Reads && read(t, s.Path) != stored && !json.Valid([]byte(src)) {
			t.Errorf("%q stored as\n%s\nwant\n%s", src, read(t, s.Path), stored)
		}
	}
	if full < 1000 || refused == 0 || more == 0 || more > 60 {
		t.Errorf("%d files with templates, %d refused, %d only Go reads", full, refused, more)
	}
}

func TestAnUnreadableFileIsNeverWrittenOver(t *testing.T) {
	for name, content := range map[string]string{
		"broken": "templates:\n- {id: a, name: one\n", "list": "- {id: a, name: one}\n", "text": "just text\n", "not a list": "templates: {id: a, name: one}\n",
		"templates text": "templates: gone\n", "bad bytes": "templates:\n- {id: a, name: \"\xff\"}\n", "open object": "{\"templates\": [\n",
	} {
		s, logs := bench(t, content)
		if got := s.List(); len(got) != 0 || !strings.Contains(logs.String(), "Could not read templates.yml") {
			t.Errorf("%s: %v, log %q", name, got, logs)
		}
		text := "x"
		_, created := s.Create("new", "a: 1")
		for what, err := range map[string]error{"create": created, "update": s.Update("a", &text, &text), "delete": s.Delete("a")} {
			var no *RefusedError
			if !errors.As(err, &no) || strings.Contains(no.Reason(), filepath.Dir(s.Path)) || no.Reason() == "" {
				t.Errorf("%s: %s gave %v", name, what, err)
			}
		}
		if err := s.Convert(); err == nil {
			t.Errorf("%s: converted", name)
		}
		if read(t, s.Path) != content || len(beside(t, s)) != 0 {
			t.Errorf("%s: the file changed or something was left beside it: %v", name, beside(t, s))
		}
	}
}

func TestAFileThatCannotBeOpenedIsNotReplaced(t *testing.T) {
	var no *RefusedError
	s, _ := bench(t, "")
	os.Mkdir(s.Path, 0o755)
	if _, err := s.Create("x", ""); !errors.As(err, &no) || strings.Contains(no.Reason(), "/") {
		t.Errorf("folder: %v", err)
	}
	s, _ = bench(t, "")
	syscall.Mkfifo(s.Path, 0o600)
	if _, err := s.Create("x", ""); !errors.As(err, &no) || strings.Contains(no.Reason(), "/") {
		t.Errorf("pipe: %v", err)
	}
	if os.Geteuid() != 0 {
		s, _ = bench(t, goodFile)
		os.Chmod(s.Path, 0o200)
		if _, err := s.Create("x", ""); !errors.As(err, &no) || no.Reason() != "Permission denied" {
			t.Errorf("no permission: %v", err)
		}
	}
}

func TestTheOldFileIsKeptOnceAndOnlyTheOwnerReadsThem(t *testing.T) {
	s, _ := bench(t, goodFile)
	first, err := s.Create("three", " z: 3\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if got := names(s); got != "two,three" || first.YAML != "z: 3" {
		t.Errorf("templates %s, %+v", got, first)
	}
	if got := beside(t, s); len(got) != 1 || got[0] != "templates.yml.before-json" || read(t, s.Path+".before-json") != goodFile {
		t.Errorf("beside the file: %v", got)
	}
	for _, p := range []string{s.Path, s.Path + ".before-json"} {
		if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %o", p, st.Mode().Perm())
		}
	}
	s, _ = bench(t, "")
	if _, err := s.Create("one", ""); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(s.Path); st.Mode().Perm() != 0o600 || len(beside(t, s)) != 0 {
		t.Errorf("new file: mode %o, %v", st.Mode().Perm(), beside(t, s))
	}
}

func TestConvert(t *testing.T) {
	s, _ := bench(t, "{templates: [{id: a, name: :x, more: kept}, {name: half}], note: 1}\n")
	if err := s.Convert(); err != nil {
		t.Fatal(err)
	}
	stored := read(t, s.Path)
	if !strings.Contains(stored, `"more": "kept"`) || !strings.Contains(stored, `"half"`) || !strings.Contains(stored, `"note": 1`) || names(s) != ":x" {
		t.Errorf("stored\n%s", stored)
	}
	os.Chmod(s.Path, 0o644)
	if err := s.Convert(); err != nil || read(t, s.Path) != stored {
		t.Errorf("converted twice: %v", err)
	}
	if st, _ := os.Stat(s.Path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", st.Mode().Perm())
	}
	s, _ = bench(t, "")
	if err := s.Convert(); err != nil {
		t.Errorf("no file: %v", err)
	}
	if _, err := os.Stat(s.Path); err == nil {
		t.Error("a file was made")
	}
}

func TestEdits(t *testing.T) {
	s, _ := bench(t, goodFile)
	text := func(v string) *string { return &v }
	before := read(t, s.Path)
	if err := s.Update("a", text(" \t\u00a0"), text("z")); !errors.Is(err, ErrNoName) || read(t, s.Path) != before {
		t.Errorf("empty name: %v", err)
	}
	if err := s.Update("gone", text(""), nil); !errors.Is(err, ErrNotFound) || read(t, s.Path) != before {
		t.Errorf("unknown: %v", err)
	}
	if _, err := s.Create(" \n", "a"); !errors.Is(err, ErrNoName) || read(t, s.Path) != before {
		t.Errorf("create without a name: %v", err)
	}
	if err := s.Update("a", nil, text("  kept as sent \n")); err != nil || s.List()[0] != (Template{"a", "one", "  kept as sent \n"}) {
		t.Errorf("%v %+v", err, s.List())
	}
	if err := s.Update("a", text(" "+strings.Repeat("\u00e9", 150)), nil); err != nil || s.List()[0].Name != strings.Repeat("\u00e9", 100) {
		t.Errorf("%v %+v", err, s.List())
	}
	if err := s.Delete("gone"); err != nil || len(s.List()) != 2 {
		t.Errorf("%v %+v", err, s.List())
	}
}

func TestIDs(t *testing.T) {
	form := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for range 1000 {
		id := newID()
		if !form.MatchString(id) || seen[id] {
			t.Fatalf("id %q", id)
		}
		seen[id] = true
	}
}

func TestTwoWritersKeepEverything(t *testing.T) {
	s, _ := bench(t, goodFile)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if _, err := (Store{Path: s.Path}).Create(fmt.Sprintf("t%d", i), ""); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(s.List()); n != 42 {
		t.Errorf("%d templates, want 42", n)
	}
}

func TestRefusalsNeverNameTheFolder(t *testing.T) {
	e := &RefusedError{Path: "/app/config/templates.yml", Err: errors.New("no backup of /app/config/templates.yml could be made")}
	if got := e.Reason(); got != "no backup of templates.yml could be made" {
		t.Errorf("%q", got)
	}
}
