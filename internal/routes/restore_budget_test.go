package routes

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func aliasedTemplate(size, aliases int) string {
	return "a: &a '{{ " + strings.Repeat("v", size) + " }}'\nx: [" + strings.TrimSuffix(strings.Repeat("*a, ", aliases), ", ") + "]\n"
}

func TestAliasesShareOneRestoreBudget(t *testing.T) {
	src := aliasedTemplate(64<<10, 2000)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	p, err := ParseText("f.yml", src)
	runtime.ReadMemStats(&after)
	if err != nil || !tooLarge(p) {
		t.Fatalf("aliased template parsed, err %v", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4*maxRestoreTotal {
		t.Fatalf("allocated %d MB for a %d byte file", grew>>20, len(src))
	}
}

func TestRepeatedLiteralPlaceholdersStayText(t *testing.T) {
	want := strings.TrimSpace(strings.Repeat("__TM_TEMPLATE_0__ ", 1200))
	p, err := ParseText("f.yml", "t: '{{ "+strings.Repeat("v", 64<<10)+" }}'\nx: '"+want+"'\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Display.M["x"]; got != want {
		t.Fatalf("literal marker text was changed (%d bytes)", len(fmt.Sprint(got)))
	}
}

func TestSmallTemplatesStillRestored(t *testing.T) {
	p, err := ParseText("f.yml", "http:\n  routers:\n    a: {rule: \"Host(`{{ .A }}`)\"}\n    b: {rule: \"{{ .B }}\"}\n")
	if err != nil {
		t.Fatal(err)
	}
	r := p.Display.M["http"].(*Dict).M["routers"].(*Dict)
	if got := r.M["a"].(*Dict).M["rule"]; got != "Host(`{{ .A }}`)" {
		t.Fatalf("%v", got)
	}
}

func TestTemplatesThroughAliasesShareOneBudget(t *testing.T) {
	if p, err := ParseText("f.yml", aliasedTemplate(100<<10, 1000)); err != nil || !tooLarge(p) {
		t.Fatalf("aliased template parsed, err %v", err)
	}
	if p, err := ParseText("f.yml", aliasedTemplate(100<<10, 100)); err != nil || tooLarge(p) {
		t.Fatalf("small fan-out refused: %v", err)
	}
}
