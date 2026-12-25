package routes

import (
	"context"
	"strings"
	"testing"
)

func TestARefusedFileGivesItsBudgetBackAndLargeOnesAreSkipped(t *testing.T) {
	const room = 1 << 20
	b := NewBudgetOf(room)
	read := func(text string) *Parsed {
		p, err := ParseTextContext(context.Background(), b, "f.yml", text)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := read("t: !x y\na: '" + strings.Repeat("v", 90<<10) + "'\n"); !tooLarge(p) || b.Left() != room {
		t.Fatalf("odd and too large %v, %d of %d left", tooLarge(p), b.Left(), room)
	}
	b = NewBudgetOf(room)
	if p := read("t: !x y\nl: [" + strings.Repeat("0,", 4000) + "0]\n"); !tooLarge(p) || b.Left() != room {
		t.Fatalf("too large %v, %d of %d left", tooLarge(p), b.Left(), room)
	}
	if p := read("a: '" + strings.Repeat("v", smallFile+1) + "'\n"); !tooLarge(p) {
		t.Error("a large file is still parsed after the memory ran out")
	}
	if p := read("a: '" + strings.Repeat("v", smallFile/2) + "'\n"); tooLarge(p) || p.Display.Len() != 1 {
		t.Error("a small file is not shown any more")
	}
}

func middlewareText(t *testing.T, text string) string {
	t.Helper()
	p, err := ParseText("f.yml", text)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := Build(buildOne(p))
	if err != nil || len(out.Middlewares) == 0 {
		t.Fatalf("%v %v", out, err)
	}
	return out.Middlewares[0].(map[string]any)["yaml"].(string)
}

func buildOne(p *Parsed) *Input {
	return &Input{Files: []*Parsed{p}, DisabledRoutes: NewDict(), Ledger: NewDict(), EntryPointMW: func() *Dict { return NewDict() },
		Fetch: func(string) (any, error) { return nil, nil }}
}

func TestTheShownMiddlewareStandsAlone(t *testing.T) {
	const head = "x: &x {a: 1}\nhttp:\n  middlewares:\n    m:\n"
	for body, want := range map[string]string{
		"      # why\n      headers:\n        a: \"{{ env `A` }}\"  # b\n":     "# why\nheaders:\n  a: \"{{ env `A` }}\"  # b\n",
		"      # why\n      headers: {a: 1}\n      headers: {a: 2}\n":          "headers:\n  a: 1\n",
		"      # why\n      headers: *x\n":                                     "headers:\n  a: 1\n",
		"      # why\n      headers: &y\n        a: 1\n    n: {headers: *y}\n": "headers:\n  a: 1\n",
		"      # why\n      headers: !t\n        a: 1\n":                       "headers:\n  a: 1\n",
	} {
		if got := middlewareText(t, head+body); got != want {
			t.Errorf("%q:\n got %q\nwant %q", body, got, want)
		}
	}
}
