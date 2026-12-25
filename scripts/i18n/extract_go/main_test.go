package main

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const fakeI18n = `package i18n

type Param struct {
	Key   string
	Value any
}
type Spec struct {
	ID, Ctx string
	Plural  *string
	N       any
	Params  []Param
}
type Translations struct{}

func (*Translations) Gettext(id string) string                        { return id }
func (*Translations) PGettext(ctx, id string) string                  { return id }
func (*Translations) NGettext(one, many string, n int64) (string, error) { return one, nil }

type Catalogs struct{}

func (*Catalogs) Gettext(tag, id string) string { return id }
func Render(s *Spec, t *Translations) string    { return s.ID }
`

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	all := map[string]string{"go.mod": "module example.test/tm\n\ngo 1.24\n", "internal/i18n/i18n.go": fakeI18n}
	for name, text := range files {
		all[name] = text
	}
	for name, text := range all {
		path := filepath.Join(root, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func read(t *testing.T, body string) result {
	t.Helper()
	return readFiles(t, map[string]string{"internal/a/a.go": "package a\n\nimport \"example.test/tm/internal/i18n\"\n\nvar T *i18n.Translations\n\n" + body}, nil, nil)
}

func readFiles(t *testing.T, files map[string]string, allowed map[string]string, data []string) result {
	t.Helper()
	out, err := extract(tree(t, files), allowed, data)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func texts(r result) string {
	seen := map[string]bool{}
	for _, m := range r.Messages {
		text := m.Msgid
		if m.Context != nil {
			text = *m.Context + "|" + text
		}
		if m.Plural != nil {
			text += "/" + *m.Plural
		}
		seen[text] = true
	}
	var out []string
	for text := range seen {
		out = append(out, text)
	}
	sort.Strings(out)
	return strings.Join(out, ";")
}

func TestTextsThatAreFound(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"plain":       {`func f() { T.Gettext("A") }`, "A"},
		"context":     {`func f() { T.PGettext("menu", "A"); (&i18n.Catalogs{}).Gettext("de", "B") }`, "B;menu|A"},
		"plural":      {`func f() { T.NGettext("%(num)d A", "%(num)d As", 2) }`, ""},
		"constant":    {"const one = \"A \" + two\nconst two = `B`\nfunc f() { T.Gettext(one) }", "A B"},
		"variable":    {`func f(x bool) { s := "A"; if x { s = "B" }; T.Gettext(s) }`, "A;B"},
		"declaration": {`func f(x bool) { var s string; if x { s = "B" }; T.Gettext(s) }`, "B"},
		"spec":        {`var S = &i18n.Spec{ID: "A %(x)s", Ctx: "c", Params: []i18n.Param{{Key: "x", Value: 1}}}`, "c|A %(x)s"},
		"spec list":   {`var S = []*i18n.Spec{{ID: "A"}, {ID: "B"}}`, "A;B"},
		"spec plural": {`func f() { many := "%(num)d As"; _ = i18n.Spec{ID: "%(num)d A", Plural: &many, N: 2} }`, "%(num)d A/%(num)d As"},
		"helper": {`func say(id string, ps ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: ps} }
func p(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }
func f() { say("A"); say("B %(x)s", p("x", 1)) }`, "A;B %(x)s"},
		"helper of a helper": {`func in(id string) string { return T.Gettext(id) }
func out(n int, id string) string { return in(id) }
func f() { out(1, "A") }`, "A"},
		"closure":  {`func f() { say := func(one, many string) i18n.Spec { return i18n.Spec{ID: one, Plural: &many} }; say("A", "As"); say("B", "Bs") }`, "A/As;B/Bs"},
		"map":      {`var m = map[string]string{"x": "A", "y": "B"}` + "\nfunc f(k string) { T.Gettext(m[k]) }", "A;B"},
		"map read": {`var m = map[string]string{"x": "A"}` + "\nfunc f(k string) { if s, ok := m[k]; ok { T.Gettext(s) } }", "A"},
		"range":    {`func f() { for _, s := range []string{"A", "B"} { T.Gettext(s) } }`, "A;B"},
		"field": {`type h struct { text string }
func (x h) serve() { T.Gettext(x.text) }
var a, b = h{"A"}, h{text: "B"}`, "A;B"},
		"returned": {`func why(n int) (int, string) { if n > 1 { return 1, "A" }; return 0, "B" }
func f() { _, s := why(1); T.Gettext(s) }`, "A;B"},
		"interface": {`type sayer interface { say(id string) string }
type s struct{}
func (s) say(id string) string { return T.Gettext(id) }
func f(x sayer) { x.say("A") }`, "A"},
		"interface of texts": {`type texts interface { Gettext(id string) string }
func f(x texts) { x.Gettext("A") }`, "A"},
		"nested": {`var S = i18n.Spec{ID: "A %(x)s", Params: []i18n.Param{{Key: "x", Value: &i18n.Spec{ID: "B"}}}}`, "A %(x)s;B"},
	} {
		got := read(t, tc.body)
		if name == "plural" {
			if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "needs a Spec with Params") {
				t.Errorf("%s: %v", name, got.Errors)
			}
			continue
		}
		if texts(got) != tc.want || len(got.Errors) > 0 {
			t.Errorf("%s: %s, want %s %v", name, texts(got), tc.want, got.Errors)
		}
	}
}

func TestTextsThatAreRefused(t *testing.T) {
	const helper = "func say(id string, ps ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: ps} }\n" +
		"func p(k string, v any) i18n.Param { return i18n.Param{Key: k, Value: v} }\n"
	for name, tc := range map[string]struct{ body, want string }{
		"plus":             {`func f(n string) { T.Gettext("A " + n) }`, "built with +"},
		"plus later":       {`func f(n string) { s := "A"; s += n; T.Gettext(s) }`, "built with +"},
		"input":            {`func f(m map[string]string) { T.Gettext(m["x"]) }`, "not a constant"},
		"unknown function": {`func f(g func() string) { T.Gettext(g()) }`, "not a constant"},
		"nobody calls":     {`func say(id string) { T.Gettext(id) }`, "nobody calls say"},
		"changed":          {`func say(id string) { id += "x"; T.Gettext(id) }` + "\nfunc f() { say(\"A\") }", "is changed in the function"},
		"passed on":        {`func say(id string) string { return T.Gettext(id) }` + "\nfunc g(func(string) string) {}\nfunc f() { g(say); say(\"A\") }", "called by its name"},
		"method value":     {`func f() { g := T.Gettext; g("A") }`, "must be called"},
		"no name":          {`func g(func(string)) {}` + "\nfunc f() { g(func(id string) { T.Gettext(id) }) }", "without a name"},
		"empty":            {`func f() { T.Gettext("") }`, "is empty"},
		"no id":            {`var S = i18n.Spec{Ctx: "x"}`, "without its ID"},
		"set later":        {`func f() { s := i18n.Spec{ID: "A"}; s.ID = "B" }`, "is set in its literal"},
		"mixed plurals":    {`func f(x bool) { a, b := "A", "As"; if x { a, b = "B", "Bs" }; _ = i18n.Spec{ID: a, Plural: &b} }`, "given together"},
		"no value":         {helper + `func f() { say("A %(x)s") }`, "no value for %(x)s"},
		"wrong name":       {helper + `func f() { say("A %(x)s", p("y", 1)) }`, "no value for %(x)s"},
		"unused":           {helper + `func f() { say("A", p("y", 1)) }`, "gets y but"},
		"no params":        {`func f() { T.Gettext("A %(x)s") }`, "needs a Spec with Params"},
		"odd percent":      {helper + `func f() { say("A %s %(x)s", p("x", 1)) }`, "not a named placeholder"},
		"helper plus":      {helper + `func f(n string) { say("A" + n) }`, "say: the text is built with +"},
		"plural name":      {`func f() { m := "As %(y)s"; _ = i18n.Spec{ID: "A", Plural: &m} }`, "no value for %(y)s"},
	} {
		got := read(t, tc.body)
		if !strings.Contains(strings.Join(got.Errors, "\n"), tc.want) {
			t.Errorf("%s: %v, want %s", name, got.Errors, tc.want)
		}
		for _, e := range got.Errors {
			if !strings.HasPrefix(e, "internal/a/a.go:") {
				t.Errorf("%s: no place in %q", name, e)
			}
		}
	}
	got := readFiles(t, map[string]string{"internal/a/a.go": `package a

import (
	"fmt"

	"example.test/tm/internal/i18n"
)

func f(t *i18n.Translations) {
	t.Gettext(fmt.Sprintf("A %d", 1))
	fmt.Sprintf(t.Gettext("A"), 1)
	fmt.Sprintf("%s", t.Gettext("B"))
}
`}, nil, nil)
	want := []string{"internal/a/a.go:10: the text is built with Sprintf, use named placeholders and Params",
		"internal/a/a.go:11: a translated text is used as a format, use a Spec with Params"}
	if !reflect.DeepEqual(got.Errors, want) || texts(got) != "A;B" {
		t.Errorf("%q %s", got.Errors, texts(got))
	}
}

func TestExceptionsAndData(t *testing.T) {
	files := map[string]string{
		"internal/a/a.go": `package a

import "example.test/tm/internal/i18n"

func Stored(id string, many string) i18n.Spec {
	s := i18n.Spec{ID: id}
	s.Plural = &many
	return s
}

func Read(m map[string]string) i18n.Spec { return i18n.Spec{ID: m["x"]} }
`,
		"internal/a/texts.json": `{"one": {"id": "A %(x)s", "params": {"x": "file"}}, "many": {"id": "%(num)d B", "plural": "%(num)d Bs"},
 "bad": {"id": "C %(y)s", "params": {"x": "x"}}, "none": {"id": ""}}`,
	}
	got := readFiles(t, files, map[string]string{"internal/a.Read": "read", "internal/a.Stored": "saved", "internal/a.Gone": "old"}, []string{"internal/a/texts.json"})
	if texts(got) != "%(num)d B/%(num)d Bs;A %(x)s" {
		t.Errorf("texts %s", texts(got))
	}
	want := []string{"internal/a.Gone: is listed as an exception (old) but does not need one", "internal/a/texts.json:bad: \"C %(y)s\" has no value for %(y)s",
		"internal/a/texts.json:none: the text is empty"}
	var rest []string
	for _, e := range got.Errors {
		if !strings.Contains(e, "nobody calls") {
			rest = append(rest, e)
		}
	}
	if !reflect.DeepEqual(rest, want) {
		t.Errorf("%q", got.Errors)
	}
}

func TestWhatIsNotRead(t *testing.T) {
	text := func(pkg, msg string) string {
		return "package " + pkg + "\n\nimport \"example.test/tm/internal/i18n\"\n\nvar S = i18n.Spec{ID: \"" + msg + "\"}\n"
	}
	got := readFiles(t, map[string]string{
		"internal/a/a.go": text("a", "A"), "internal/a/a_test.go": text("a", "Test"), "contract/a.go": text("contract", "Contract"),
		"third_party/a.go": text("third", "Third"), "internal/a/a_windows.go": "package a\n\nimport \"example.test/tm/internal/i18n\"\n\nvar W = i18n.Spec{ID: \"W\"}\n",
		"internal/help/help.go": "package help\n\nimport (\n\t\"testing\"\n\n\t\"example.test/tm/internal/i18n\"\n)\n\nvar S = i18n.Spec{ID: \"Help\"}\nvar _ testing.T\n",
	}, nil, nil)
	if texts(got) != "A" || len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "a_windows.go: holds texts but is not built for Linux") {
		t.Errorf("%s %v", texts(got), got.Errors)
	}
}

func TestCodeThatDoesNotBuildIsAnError(t *testing.T) {
	if _, err := extract(tree(t, map[string]string{"internal/a/a.go": "package a\n\nfunc f() { nothing() }\n"}), nil, nil); err == nil {
		t.Error("no error")
	}
}
