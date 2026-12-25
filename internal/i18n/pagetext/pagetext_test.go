package pagetext

import (
	"go/ast"
	"go/parser"
	"go/token"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

func german(t *testing.T, entries string) *i18n.Translations {
	t.Helper()
	dir := t.TempDir()
	folder := filepath.Join(dir, "de", "LC_MESSAGES")
	os.MkdirAll(folder, 0o755)
	os.WriteFile(filepath.Join(dir, "LINGUAS"), []byte("de\n"), 0o644)
	os.WriteFile(filepath.Join(folder, "messages.po"), []byte("msgid \"\"\nmsgstr \"\"\n\n"+entries), 0o644)
	return i18n.Load(dir).For("de")
}

func render(t *testing.T, tr *i18n.Translations, src string, data any) (string, error) {
	t.Helper()
	set, err := template.New("page").Funcs(Funcs(tr)).Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	err = set.Execute(&b, data)
	return b.String(), err
}

const entries = `msgid "Hello %(name)s"
msgstr "Hallo <b> %(name)s"

msgctxt "button"
msgid "Save"
msgstr "Sichern & \"gut\""

msgid "Save"
msgstr "Speichern"

msgid "%(num)d rows"
msgstr "%(num)d Zeilen"

msgid "Broken %(name)s"
msgstr "Kaputt %(other)s"

msgid "Known in %(context)s"
msgstr "Bekannt"
`

func TestTextsInAPage(t *testing.T) {
	tr := german(t, entries)
	for _, tc := range []struct{ src, want string }{
		{`<p>{{t "Save"}}</p>`, `<p>Speichern</p>`},
		{`<p>{{tp "button" "Save"}}</p>`, `<p>Sichern &amp; &#34;gut&#34;</p>`},
		{`<p title="{{tp "button" "Save"}}"></p>`, `<p title="Sichern &amp; &#34;gut&#34;"></p>`},
		{`<p>{{t "Hello %(name)s" "name" .}}</p>`, `<p>Hallo &lt;b&gt; &lt;i a=&#39;1&#39;&gt;&amp;amp;</p>`},
		{`<p>{{t "Hello %(name)s" "name" (tag "code" . "class_" "x" "data_state" "on")}}</p>`,
			`<p>Hallo &lt;b&gt; <code class="x" data-state="on">&lt;i a=&#39;1&#39;&gt;&amp;amp;</code></p>`},
		{`<p>{{t "%(num)d rows" "num" 7}}</p>`, `<p>7 Zeilen</p>`},
		{`<p>{{t "Broken %(name)s" "name" "x"}}</p>`, `<p>Broken x</p>`},
		{`<p>{{t "Unknown <text>"}}</p>`, `<p>Unknown &lt;text&gt;</p>`},
		{`<p>{{tp "a<b" "In %(context)s"}}</p>`, `<p>In a&lt;b</p>`},
		{`<p>{{tag "b" (t "Save")}}{{tag "br" ""}}{{tag "a" "x" "href" "/a?b=1&c=2"}}{{tag "a" "x" "href" "/"}}</p>`,
			`<p><b>Speichern</b><br><a href="/a?b=1&amp;c=2">x</a><a href="/">x</a></p>`},
	} {
		got, err := render(t, tr, tc.src, `<i a='1'>&amp;`)
		if err != nil || got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s (%v)", tc.src, got, tc.want, err)
		}
	}
}

func TestRefusedInAPage(t *testing.T) {
	for _, src := range []string{
		`{{t "Hello %(name)s"}}`, `{{t "Hello %(name)s" "name"}}`, `{{t "Hello %(name)s" 5 "name"}}`, `{{t "100% sure"}}`,
		`{{tag "script" "x"}}`, `{{tag "img" ""}}`, `{{tag "a" "x" "onclick" "x()"}}`, `{{tag "a" "x" "srcdoc" "x"}}`,
		`{{tag "a" "x" "style-src" "x"}}`, `{{tag "a" "x" "a b" "x"}}`, `{{tag "a" "x" "href"}}`, "{{tag \"a\" \"x\" \"id\\n\" \"x\"}}",
		`{{tag "a" "x" "href" "javascript:alert(1)"}}`, `{{tag "a" "x" "href" "//evil.test"}}`, `{{tag "a" "x" "href" "/\\evil.test"}}`,
		`{{tag "a" "x" "href" " data:text/html,x"}}`, `{{tag "a" "x" "href_" "javascript:alert(1)"}}`,
	} {
		if got, err := render(t, i18n.Null, src, nil); err == nil {
			t.Errorf("%s gives %s", src, got)
		}
	}
}

func TestANameWithoutAValueIsNamedInTheError(t *testing.T) {
	for _, src := range []string{`{{t "Hello %(name)s" "name"}}`, `{{tag "a" "x" "href"}}`} {
		if _, err := render(t, i18n.Null, src, nil); err == nil || !strings.Contains(err.Error(), "a name without a value") {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestCapturedPartIsEscapedWhereItStands(t *testing.T) {
	var set *template.Template
	set = template.New("page").Funcs(Funcs(i18n.Null)).Funcs(template.FuncMap{
		"captured": func(name string, data any) (template.HTML, error) { return Captured(set, name, data) },
	})
	template.Must(set.Parse(`{{define "link"}}<button onclick="go({{.}})">{{.}}</button>{{end}}<p>{{t "See %(link)s." "link" (captured "link" .)}}</p>`))
	var b strings.Builder
	if err := set.Execute(&b, `<x>"`); err != nil {
		t.Fatal(err)
	}
	want := `<p>See <button onclick="go(&#34;\u003cx\u003e\&#34;&#34;)">&lt;x&gt;&#34;</button>.</p>`
	if b.String() != want {
		t.Errorf("\n got %s\nwant %s", b.String(), want)
	}
	if _, err := Captured(set, "nothing", nil); err == nil {
		t.Error("a part that does not exist")
	}
}

var trusted = map[string]bool{"HTML": true, "HTMLAttr": true, "JS": true, "JSStr": true, "CSS": true, "URL": true, "Srcset": true}

func TestReadyMadeMarkupIsMadeHereOnly(t *testing.T) {
	root, here := localetest.Root(t), 0
	for _, part := range []string{"cmd", "internal"} {
		filepath.WalkDir(filepath.Join(root, part), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			name := ""
			for _, spec := range file.Imports {
				if spec.Path.Value == `"html/template"` {
					if name = "template"; spec.Name != nil {
						name = spec.Name.Name
					}
				}
			}
			if name == "." {
				t.Errorf("%s: html/template without its name", path)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || !trusted[sel.Sel.Name] {
					return true
				}
				if of, ok := sel.X.(*ast.Ident); ok && name != "" && of.Name == name {
					if filepath.Base(path) == "pagetext.go" {
						here++
					} else {
						t.Errorf("%s: template.%s, only pagetext makes trusted markup", path, sel.Sel.Name)
					}
				}
				return true
			})
			return nil
		})
	}
	if here == 0 {
		t.Error("the test does not see pagetext.go")
	}
}
