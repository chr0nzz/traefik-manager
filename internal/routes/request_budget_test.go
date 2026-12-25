package routes

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"go.yaml.in/yaml/v3"
)

func aliasedFiles(t *testing.T, n int) []string {
	dir := t.TempDir()
	src := aliasedTemplate(100<<10, 300)
	if p, err := ParseText("one.yml", src); err != nil || tooLarge(p) {
		t.Fatalf("one file is refused on its own: %v", err)
	}
	paths := make([]string, n)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("f%02d.yml", i))
		os.WriteFile(paths[i], []byte(src), 0o600)
	}
	return paths
}

func liveAfter(t *testing.T, f func() any) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	keep := f()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(keep)
	if after.HeapAlloc < before.HeapAlloc {
		return 0
	}
	return after.HeapAlloc - before.HeapAlloc
}

func TestManyFilesShareOneRequestBudget(t *testing.T) {
	paths := aliasedFiles(t, 60)
	refused := 0
	live := liveAfter(t, func() any {
		b := NewBudget()
		var kept []*Parsed
		for _, p := range paths {
			f, err := ReadFileContext(context.Background(), b, p)
			if err != nil {
				t.Fatal(err)
			}
			if tooLarge(f) {
				refused++
			}
			kept = append(kept, f)
		}
		return kept
	})
	if refused == 0 || refused == 60 {
		t.Fatalf("%d of 60 aliased files refused with one budget", refused)
	}
	if live > 3*RequestBudget {
		t.Fatalf("%d MB live after the request budget ran out", live>>20)
	}
}

func tooLarge(p *Parsed) bool {
	return p != nil && p.Error != nil && *p.Error == TooLarge && p.Display.Len() == 0
}

func aliasedMappings() string {
	var b strings.Builder
	b.WriteString("a: &a {")
	for i := range 1000 {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "k%d: v", i)
	}
	b.WriteString("}\nx: [" + strings.TrimSuffix(strings.Repeat("*a, ", 90), ", ") + "]\n")
	return b.String()
}

func TestRequestBudgetCoversRawReads(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dynamic.yml")
	os.WriteFile(target, []byte("http:\n  routers:\n    web: {rule: Host(`w`), service: s, middlewares: [m]}\n"), 0o600)
	paths := []string{target}
	for i := range 12 {
		p := filepath.Join(dir, fmt.Sprintf("f%02d.yml", i))
		os.WriteFile(p, []byte("x: '"+strings.Repeat("v", 3<<20)+"'\n"), 0o600)
		paths = append(paths, p)
	}
	one := &RawEnv{Paths: paths[:2], Realpath: pypath.Realpath, BackupDir: filepath.Join(dir, "b"), T: i18n.Null}
	if r := RawGet(one, "dynamic.yml::web"); r.Outcome != RawShown {
		t.Fatalf("raw view over one large file refused: %v", r)
	}
	env := &RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(dir, "b"), T: i18n.Null, Budget: NewBudgetOf(48 << 20)}
	if r := RawGet(env, "dynamic.yml::web"); r.Code != "raw_too_large" {
		t.Fatalf("raw view over 12 large files: %v", r)
	}
}

func TestSmallRequestsFitTheBudget(t *testing.T) {
	b := NewBudget()
	dir := t.TempDir()
	for i := range 200 {
		p := filepath.Join(dir, fmt.Sprintf("f%d.yml", i))
		os.WriteFile(p, []byte(fmt.Sprintf("http:\n  routers:\n    r%d: {rule: \"Host(`r%d`)\", service: s}\n", i, i)), 0o600)
		if _, err := ReadFileContext(context.Background(), b, p); err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
	}
	if b.Left() >= RequestBudget || b.Left() < RequestBudget-RequestBudget/8 {
		t.Fatalf("200 small files left %d of the budget", b.Left())
	}
}

func TestAliasedMappingsShareOneRequestBudget(t *testing.T) {
	src := aliasedMappings()
	if p, err := ParseText("one.yml", src); err != nil || tooLarge(p) {
		t.Fatalf("one file is refused on its own: %v", err)
	}
	budget := NewBudgetOf(RequestBudget)
	for i := range 12 {
		if p, err := ParseTextContext(context.Background(), budget, fmt.Sprintf("f%d.yml", i), src); err != nil {
			t.Fatal(err)
		} else if tooLarge(p) {
			return
		}
	}
	t.Fatal("12 files of aliased mappings read with one budget")
}

func TestLargePlainFilesShareOneRequestBudget(t *testing.T) {
	src := "x: '" + strings.Repeat("v", 3<<20) + "'\n"
	b := NewBudgetOf(48 << 20)
	for i := range 12 {
		if p, err := ParseTextContext(context.Background(), b, fmt.Sprintf("f%d.yml", i), src); err != nil {
			t.Fatal(err)
		} else if tooLarge(p) {
			if i < 4 {
				t.Fatalf("file %d is refused", i)
			}
			if p, err := ParseTextContext(context.Background(), b, "small.yml", "a: 1\n"); err != nil || tooLarge(p) {
				t.Fatalf("a small file after a large one is refused: %v", err)
			}
			return
		}
	}
	t.Fatal("12 files of 3 MB read with one budget")
}

func manyRouters(n int) string {
	var b strings.Builder
	b.WriteString("http:\n  routers:\n")
	for i := range n {
		fmt.Fprintf(&b, "    r%d: {rule: \"Host(`r%d`)\", service: s}\n", i, i)
	}
	return b.String()
}

func TestRawValuesSpendTheRequestBudget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dynamic.yml")
	src := manyRouters(2000) + "    web: {rule: Host(`w`), service: s}\n"
	os.WriteFile(target, []byte(src), 0o600)
	newEnv := func(n int64) *RawEnv {
		return &RawEnv{Paths: []string{target}, Realpath: pypath.Realpath, BackupDir: filepath.Join(dir, "b"), T: i18n.Null, Budget: NewBudgetOf(n)}
	}
	if r := RawGet(newEnv(RequestBudget), "dynamic.yml::web"); r.Outcome != RawShown {
		t.Fatalf("raw view refused: %v", r)
	}
	if r := RawGet(newEnv(int64(rawByteCost*len(src))+1<<20), "dynamic.yml::web"); r.Code != "raw_too_large" {
		t.Fatalf("raw values not charged: %v", r)
	}
	content := manyRouters(1500)
	env := newEnv(int64(rawByteCost*len(src)) + 2000*5*valueCost)
	if r := RawSave(env, "dynamic.yml::web", RawSaveInput{Content: content}); r.Writes() || r.Reply.Code != "raw_too_large" {
		t.Fatalf("user text values not charged: %v", r.Reply)
	}
}

func TestNodesAreChargedBeforeTheTreeIsBuilt(t *testing.T) {
	if n, ok := yaml.CountNodes([]byte("a: &x 1\nb: [*x, 2]\n"), 100); !ok || n != 8 {
		t.Fatalf("counted %d %v, want 8", n, ok)
	}
	if n, ok := yaml.CountNodes([]byte("[1, 2, 3, 4]"), 3); ok || n != 4 {
		t.Fatalf("limit: %d %v", n, ok)
	}
	if _, ok := yaml.CountNodes([]byte("a: [1"), 100); ok {
		t.Fatal("broken YAML counted")
	}
	src := "x: [" + strings.TrimSuffix(strings.Repeat("0,", 4<<20), ",") + "]\n"
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	big, err := ParseTextContext(context.Background(), NewBudget(), "big.yml", src)
	runtime.ReadMemStats(&after)
	if err != nil || !tooLarge(big) {
		t.Fatalf("4M values read in one request: %v", err)
	}
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 128<<20 {
		t.Fatalf("%d MiB allocated before the refusal", alloc>>20)
	}
	b := NewBudget()
	if _, err := ParseTextContext(context.Background(), b, "small.yml", "x: [1, 2, 3]\n"); err != nil {
		t.Fatal(err)
	}
	if spent := RequestBudget - b.Left(); spent != 7*valueCost+rawByteCost*13 {
		t.Fatalf("spent %d, want each node charged once", spent)
	}
}
