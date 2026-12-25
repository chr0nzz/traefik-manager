package dashboard

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const goodFile = "custom_groups:\n  - {name: one, routes: [a]}\nroute_overrides: {}\nservers:\n  a1:\n    custom_groups:\n      - {name: two, routes: [b]}\n    route_overrides: {}\n"

var broken = map[string]string{
	"broken": "custom_groups: [{name: one}\nservers: {}\n", "text": "just text\n", "list": "- name: one\n", "bad bytes": "custom_groups:\n  - name: \"\xff\"\n",
	"control": "custom_groups: [\"\x01\"]\n", "open object": "{\"custom_groups\": [\n",
}

type configBench struct {
	Config
	logs bytes.Buffer
}

func newConfig(t *testing.T, content string) *configBench {
	t.Helper()
	b := &configBench{}
	b.Config = Config{Path: filepath.Join(t.TempDir(), "dashboard.yml"), Error: log.New(&b.logs, "", 0)}
	if content != "" {
		os.WriteFile(b.Path, []byte(content), 0o644)
	}
	return b
}

func (b *configBench) kept(t *testing.T, pattern string) []string {
	t.Helper()
	list, err := filepath.Glob(b.Path + pattern)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (b *configBench) names(t *testing.T, server string) string {
	t.Helper()
	s, err := b.Read().Scope(server)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range s.Groups {
		n, _ := g.(yamlrt.Map).Get("name")
		out = append(out, fmt.Sprint(n))
	}
	return strings.Join(out, ",")
}

func group(name string) Scope {
	return Scope{Groups: []any{yamlrt.Map{{Key: "name", Value: name}}}, Overrides: yamlrt.Map{}}
}

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAnUnreadableFileIsKeptBesideTheNewOne(t *testing.T) {
	for name, content := range broken {
		for _, server := range []string{"", "a1"} {
			b := newConfig(t, content)
			if got := b.names(t, server); got != "" || read(t, b.Path) != content || len(b.kept(t, ".corrupt-*")) != 0 {
				t.Errorf("%s: reading gave %q or changed the file", name, got)
			}
			for range 2 {
				if err := b.Save(server, group("new")); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
			kept := b.kept(t, ".corrupt-*")
			if len(kept) != 1 || read(t, kept[0]) != content || b.names(t, server) != "new" {
				t.Errorf("%s: kept %q, groups %q", name, kept, b.names(t, server))
			}
			if !strings.Contains(b.logs.String(), "it was kept as "+b.Path+".corrupt-") {
				t.Errorf("%s: log %q", name, b.logs.String())
			}
		}
	}
}

func TestTheSaveIsRefusedWhenTheFileCannotBeKept(t *testing.T) {
	defer func() { renameFile = os.Rename }()
	renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: syscall.EACCES} }
	b := newConfig(t, broken["broken"])
	var no *RefusedError
	if err := b.Save("", group("new")); !errors.As(err, &no) || no.Reason() != "Permission denied" {
		t.Fatalf("%v", err)
	}
	if read(t, b.Path) != broken["broken"] || len(b.kept(t, ".corrupt-*")) != 0 {
		t.Fatal("the file changed or an empty copy was left")
	}
}

func TestABindMountedUnreadableFileIsCopied(t *testing.T) {
	defer func() { renameFile = os.Rename }()
	for _, code := range []error{syscall.EBUSY, syscall.EXDEV} {
		renameFile = func(string, string) error { return &os.LinkError{Op: "rename", Err: code} }
		b := newConfig(t, broken["broken"])
		if err := b.Save("", group("new")); err != nil {
			t.Fatal(err)
		}
		kept := b.kept(t, ".corrupt-*")
		if len(kept) != 1 || read(t, kept[0]) != broken["broken"] || b.names(t, "") != "new" {
			t.Fatalf("kept %q, groups %q", kept, b.names(t, ""))
		}
		if st, _ := os.Stat(kept[0]); st.Mode().Perm() != 0o600 {
			t.Errorf("copy has mode %v", st.Mode())
		}
	}
}

func TestFilesThatCannotBeOpenedAreNotReplaced(t *testing.T) {
	var no *RefusedError
	if os.Geteuid() != 0 {
		b := newConfig(t, goodFile)
		os.Chmod(b.Path, 0o200)
		if err := b.Save("", group("new")); !errors.As(err, &no) || no.Reason() != "Permission denied" {
			t.Errorf("no permission: %v", err)
		}
		os.Chmod(b.Path, 0o600)
		if read(t, b.Path) != goodFile || len(b.kept(t, ".*-*")) != 0 {
			t.Error("the file changed")
		}
	}
	b := newConfig(t, "")
	os.Mkdir(b.Path, 0o755)
	if err := b.Save("", group("new")); !errors.As(err, &no) {
		t.Errorf("folder: %v", err)
	}
	b = newConfig(t, "")
	syscall.Mkfifo(b.Path, 0o600)
	if err := b.Save("", group("new")); !errors.As(err, &no) {
		t.Errorf("pipe: %v", err)
	}
}

func TestSavesKeepTheOtherScopesAndKeys(t *testing.T) {
	b := newConfig(t, goodFile+"note: keep\n")
	if err := b.Save("a2", group("three")); err != nil {
		t.Fatal(err)
	}
	if err := b.Save(" host ", group("host")); err != nil {
		t.Fatal(err)
	}
	if b.names(t, "") != "host" || b.names(t, "a1") != "two" || b.names(t, "a2") != "three" || !strings.Contains(read(t, b.Path), `"note": "keep"`) {
		t.Errorf("file\n%s", read(t, b.Path))
	}
	if got := b.kept(t, ".before-json*"); len(got) != 1 || read(t, got[0]) != goodFile+"note: keep\n" {
		t.Errorf("backups %q", got)
	}
}

func TestConvert(t *testing.T) {
	b := newConfig(t, "{custom_groups: [{name: :x, routes: []}, {name: \"a\\ud800b\"}], servers: {a1: {custom_groups: [{name: !!binary aGk=}]}}}\n")
	if err := b.Convert(); err != nil {
		t.Fatal(err)
	}
	first := read(t, b.Path)
	if !strings.HasPrefix(first, "{\n  \"custom_groups\": [\n") || b.names(t, "") != ":x,a\ufffdb" || b.names(t, "a1") != "hi" || len(b.kept(t, ".before-json*")) != 1 {
		t.Errorf("file\n%s\nhost %q, a1 %q", first, b.names(t, ""), b.names(t, "a1"))
	}
	if err := b.Convert(); err != nil || read(t, b.Path) != first {
		t.Errorf("converted twice: %v", err)
	}
	for name, content := range broken {
		b := newConfig(t, content)
		if err := b.Convert(); err == nil || read(t, b.Path) != content || len(b.kept(t, ".*-*")) != 0 {
			t.Errorf("%s: %v, or the file changed", name, err)
		}
	}
	for _, content := range []string{"", "\n", "# only a comment\n", "null\n", "[]\n"} {
		b := newConfig(t, content)
		if err := b.Convert(); err != nil || len(b.kept(t, ".before-json*")) != 0 {
			t.Errorf("%q: %v", content, err)
		}
	}
}

func TestSavesShareTheFileLock(t *testing.T) {
	b := newConfig(t, goodFile)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if err := (Config{Path: b.Path}).Save(fmt.Sprintf("s%d", i), group(fmt.Sprintf("g%d", i))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range 40 {
		if got := b.names(t, fmt.Sprintf("s%d", i)); got != fmt.Sprintf("g%d", i) {
			t.Errorf("s%d: %q", i, got)
		}
	}
}
