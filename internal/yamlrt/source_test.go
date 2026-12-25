package yamlrt

import (
	"fmt"
	"strings"
	"testing"
)

func parsedText(t *testing.T, text string) *Source {
	t.Helper()
	s, p := ParseSource(text, NewTextHider(), nil)
	if p != nil {
		t.Fatal(p)
	}
	return s
}

func TestSourceFindsOnlyRealComments(t *testing.T) {
	s := parsedText(t, "a: 'x # no' # one\nb: \"q\\\" # no\n  # no\" # two\nc: | # three\n  # no\n\n  t\nd: x#no # four\ne: it's # five\n#six\nf: {a: 'b', # seven\n  c: \"d # no\"}\ng: >+\n  t\n\n# eight\n")
	var got []string
	for _, c := range s.Comments {
		got = append(got, fmt.Sprintf("%d:%s", c.Line, c.Text))
	}
	want := "1:# one 3:# two 4:# three 8:# four 9:# five 10:#six 11:# seven 16:# eight"
	if strings.Join(got, " ") != want {
		t.Fatalf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestSourceProblems(t *testing.T) {
	for text, want := range map[string]Problem{
		"a: 1\nb: [\n":                     {Kind: BadSyntax, Line: 2},
		"a: 1\nb: *x\n":                    {Kind: BadSyntax, Line: 2, Name: "x"},
		"a: 1\nb: \u0085\n":                {Kind: BadCharacter, Line: 2},
		"a: 1\nb: \x01\n":                  {Kind: BadCharacter, Line: 2},
		"a: 1\nb: \xff\n":                  {Kind: BadCharacter, Line: 2},
		"a: 1\n\nb: '{{ x\n }}'\n":         {Kind: SplitTemplate, Line: 3},
		"a: 1\n---\nb: 1\n":                {Kind: SecondDocument, Line: 2},
		"a: 1\nb:\n  c: 1\n  \"c\": 2\n":   {Kind: RepeatedKey, Line: 4, First: 3, Name: "c"},
		"a: 1\n\"{{ x }}\": 1\n{{ x }}: 2": {Kind: RepeatedKey, Line: 3, First: 2, Name: "{{ x }}"},
	} {
		_, p := ParseSource(text, NewTextHider(), nil)
		if p == nil || p.Kind != want.Kind || p.Line != want.Line || p.First != want.First || p.Name != want.Name {
			t.Errorf("%q: %+v, want %+v", text, p, want)
		} else if !strings.Contains(p.Text(), fmt.Sprintf("line %d", want.Line)) {
			t.Errorf("%q: %q does not name line %d", text, p.Text(), want.Line)
		}
	}
	if _, p := ParseSource("a: 1\n", NewTextHider(), func(string) bool { return false }); p == nil || p.Kind != TooLarge {
		t.Fatalf("%+v", p)
	}
}

func TestSourceTextIsTheSameBytes(t *testing.T) {
	for _, text := range []string{"", "\n", "a: 1", "a: 1\r\nb: 2", "\ufeffa: 1\r\n", "a: 1\r\nb: 2\n", "{}\n# x\n\n", "a: 1\n...\n"} {
		if got := parsedText(t, text).Text(); got != text {
			t.Errorf("%q became %q", text, got)
		}
		if got, ok := parsedText(t, text).Edit().Text(); !ok || got != text {
			t.Errorf("%q edited to %q", text, got)
		}
	}
}

func TestSameNodes(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"{a: 1, b: [x, 'y']}", "b:\n- 'x'\n- y\na: +1", true},
		{"{a: '1'}", "{a: 1}", false},
		{"{a: !!str 1}", "{a: '1'}", true},
		{"{a: !x 1}", "{a: 1}", false},
		{"{a: ~}", "a:", true},
		{"{a: True}", "{a: true}", true},
		{"{a: 1}", "{a: 1, b: 1}", false},
		{"{a: &q [1], b: *q}", "{a: [1], b: [1]}", true},
	} {
		cmp := &Comparer{Left: 1000}
		if got := cmp.Same(parsedText(t, c.a).Root, parsedText(t, c.b).Root); got != c.same {
			t.Errorf("%s and %s: %v", c.a, c.b, got)
		}
	}
	bomb := "a: &a [x,x,x,x,x,x,x,x]\n"
	for i := range 12 {
		bomb += fmt.Sprintf("%c: &%c [%s]\n", 'b'+i, 'b'+i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*%c,", 'a'+i), 8), ","))
	}
	cmp := &Comparer{Left: 1 << 16}
	if cmp.Same(parsedText(t, bomb).Root, parsedText(t, bomb).Root) || !cmp.Spent() {
		t.Fatal("aliases compared without a limit")
	}
}

func TestBlankLinesOfBlockTextBelongToTheEntry(t *testing.T) {
	s := parsedText(t, "a:\n  x: |+\n    t\n\n\nb: 1\n\n\nc: 1\n")
	if e := s.Top().Entry("a"); e.End != 6 {
		t.Fatalf("a ends at line %d", e.End)
	}
	if e := s.Top().Entry("b"); e.End != 7 {
		t.Fatalf("b ends at line %d", e.End)
	}
}
