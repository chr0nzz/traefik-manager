package pagecorpus

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func pageOf(t *testing.T, c *Corpus, name string) string {
	t.Helper()
	for _, x := range c.Cases {
		if x.Request == name {
			return x.Page
		}
	}
	t.Fatalf("no case %s", name)
	return ""
}

func TestCorpusHasEveryPage(t *testing.T) {
	c := Load(t)
	if len(c.Languages) < 16 {
		t.Fatalf("%d languages", len(c.Languages))
	}
	titles := map[string]string{"index-full": "id=\"routeForm\"", "index-empty": "id=\"mwStaticEmpty\"", "signin": "name=\"password\"",
		"signin-oidc-only": "/auth/oidc/login", "code": "name=\"code\"", "forced": "name=\"new_password\"", "setup": "id=\"setupForm\"",
		"setup-temporary": "const TEMP_PW_MODE = true;", "reset": "name=\"current\"", "reset-code": "name=\"code\""}
	for _, tag := range c.Languages {
		for name, part := range titles {
			page := pageOf(t, c, tag+"/"+name)
			if !strings.Contains(page, part) || !strings.Contains(page, `<html lang="`+tag+`"`) {
				t.Errorf("%s/%s is another page", tag, name)
			}
		}
	}
	for _, x := range c.Cases {
		if x.Runs == nil {
			continue
		}
		if !strings.HasSuffix(strings.TrimSpace(x.Page), "</html>") {
			t.Errorf("%s ends early", x.Request)
		}
		if strings.Count(x.Page, c.AssetVersion) < 2 {
			t.Errorf("%s has no asset version", x.Request)
		}
		formless := strings.Contains(x.Page, "/auth/oidc/login") && !strings.Contains(x.Page, "<form")
		if token := tokenOf(x); token == "" || strings.Contains(x.Page, `"`+token+`"`) == formless {
			t.Errorf("%s: a form without a CSRF token, or a token without a form", x.Request)
		}
	}
}

func tokenOf(x Case) string {
	for _, raw := range []json.RawMessage{x.Cookie, x.Session} {
		var s map[string]any
		json.Unmarshal(raw, &s)
		if v, ok := s["csrf_token"].(string); ok {
			return v
		}
	}
	return ""
}

func TestV1PagesAreTheSameAsThemselves(t *testing.T) {
	c, js := Load(t), NewScripts(t)
	js.all = true
	pages := 0
	for _, x := range c.Cases {
		if x.Runs == nil {
			continue
		}
		pages++
		for _, d := range js.Compare(x.Page, x.Page, 3) {
			t.Errorf("%s: %s", x.Request, d)
		}
	}
	if pages < 600 {
		t.Fatalf("only %d pages", pages)
	}
}

var (
	jsonBlock = regexp.MustCompile(`(<script type="application/json" id="i18n-catalog">)(.*)(</script>)`)
	dataMW    = regexp.MustCompile(`data-mw='([^']*)'`)
	appData   = regexp.MustCompile(`JSON\.parse\(("(?:[^"\\]|\\.)*")\)`)
	jsValue   = regexp.MustCompile(`(?m)^((?:const|let) \w+ += )([\[{].*);$`)
)

var compacted = map[string]string{}

func compact(t *testing.T, raw string) string {
	t.Helper()
	if out, ok := compacted[raw]; ok {
		return out
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%v in %.80s", err, raw)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.Encode(v)
	compacted[raw] = strings.TrimSpace(b.String())
	return compacted[raw]
}

func asGoWritesIt(t *testing.T, page string) string {
	page = jsonBlock.ReplaceAllStringFunc(page, func(m string) string {
		p := jsonBlock.FindStringSubmatch(m)
		return p[1] + compact(t, p[2]) + p[3]
	})
	page = dataMW.ReplaceAllStringFunc(page, func(m string) string {
		return `data-mw="` + html.EscapeString(compact(t, html.UnescapeString(dataMW.FindStringSubmatch(m)[1]))) + `"`
	})
	page = appData.ReplaceAllStringFunc(page, func(m string) string {
		var text string
		if err := json.Unmarshal([]byte(appData.FindStringSubmatch(m)[1]), &text); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(compact(t, text))
		return "JSON.parse(" + string(b) + ")"
	})
	return jsValue.ReplaceAllStringFunc(page, func(m string) string {
		p := jsValue.FindStringSubmatch(m)
		if !json.Valid([]byte(p[2])) {
			return m
		}
		return p[1] + " " + compact(t, p[2]) + " ;"
	})
}

func TestAnotherSpellingIsTheSamePage(t *testing.T) {
	c, js := Load(t), NewScripts(t)
	changed := 0
	for _, x := range c.Cases {
		if x.Runs == nil {
			continue
		}
		page := asGoWritesIt(t, x.Page)
		if page != x.Page {
			changed++
		}
		for _, d := range js.Compare(x.Page, page, 3) {
			t.Errorf("%s: %s", x.Request, d)
		}
	}
	if changed < 600 {
		t.Fatalf("only %d pages were written another way", changed)
	}
	v1 := `<a onclick="go(&#34;x&#34;)" title="a&#39;b">&amp;é</a><script>const a = 'x<'; f(5);</script>`
	for _, same := range []string{
		`<a onclick='go("x")' title="a'b">&amp;&eacute;</a><script>const a = "x\u003c"; f( 5 )</script>`,
		`<a onclick="go('x');" title="a&#x27;b">&#38;é</a><script>/* note */ const a = 'x\x3c'; f(5.0);</script>`,
	} {
		if d := js.Compare(v1, same, 3); len(d) != 0 {
			t.Errorf("%s: %q", same, d)
		}
	}
}

func TestAddressesAreTheSameWhenABrowserSendsTheSame(t *testing.T) {
	js := NewScripts(t)
	page := func(address string) string { return `<a href="` + address + `">x</a>` }
	for _, tc := range []struct {
		v1, other string
		same      bool
	}{
		{"/t&#39;&quot;&lt;m&gt;/é", "/t%27%22%3cm%3e/%c3%a9", true},
		{"/a?b=%2Fx", "/a?b=%2Fx", true},
		{"/a?b=%2Fx", "/a?b=/x", false},
		{"/a", "javascript:a", false},
		{"/a", "/a/", false},
		{"/a", "/A", false},
	} {
		if d := js.Compare(page(tc.v1), page(tc.other), 3); (len(d) == 0) != tc.same {
			t.Errorf("%s and %s: %q", tc.v1, tc.other, d)
		}
	}
	if d := js.Compare(`<a title="'">`, `<a title="%27">`, 3); len(d) == 0 {
		t.Error("only addresses may be written with %")
	}
}

func TestDamageIsNoticed(t *testing.T) {
	c, js := Load(t), NewScripts(t)
	for _, d := range []struct{ name, page, old, new, want string }{
		{"the word false instead of the value", "en/setup", "const TEMP_PW_MODE = false;", `const TEMP_PW_MODE = "false";`, `string "false", v1 has boolean false`},
		{"the value turned round", "en/setup", "const TEMP_PW_MODE = false;", "const TEMP_PW_MODE = true;", "boolean true"},
		{"a number in quotes", "en/index-full", `setLogLines(250)`, `setLogLines(&#34;250&#34;)`, `string "250", v1 has number 250`},
		{"another number", "en/index-full", `setLogLines(250)`, `setLogLines(251)`, "number 251"},
		{"another attribute", "en/signin", `autocomplete="current-password"`, `autocomplete="new-password"`, "attribute autocomplete"},
		{"a missing attribute", "en/signin", ` autocomplete="current-password"`, "", "attribute"},
		{"an empty attribute more", "en/signin", ` autocomplete="current-password"`, ` autocomplete="current-password" autofocus2`, "attribute"},
		{"a missing text", "en/index-full", `Middleware Templates</h2>`, `</h2>`, "v1 has text"},
		{"another text", "en/index-full", `Middleware Templates</h2>`, `Middleware templates</h2>`, "Middleware templates"},
		{"a space less", "en/index-full", "Traefik <span", "Traefik<span", `v1 has "Traefik "`},
		{"a missing tag", "en/index-full", `<div class="side-nav-backdrop" id="sideNavBackdrop" onclick="closeSideNavDrawer()"></div>`, "", "sideNavBackdrop"},
		{"another tag", "en/signin", "</form>", "</div>", "v1 has"},
		{"another handler", "en/index-full", `onclick="openTemplatesPanel()"`, `onclick="closeTemplatesPanel()"`, "attribute onclick"},
		{"an empty handler", "en/index-full", `onclick="openTemplatesPanel()"`, `onclick=""`, "attribute onclick"},
		{"a broken handler", "en/index-full", `onclick="openTemplatesPanel()"`, `onclick="openTemplatesPanel("`, "cannot be parsed"},
		{"another argument in a handler", "en/index-full", `,&#34;http&#34;)`, `,&#34;tcp&#34;)`, ""},
		{"another script value", "en/index-full", `const MULTI_CONFIG         = true;`, `const MULTI_CONFIG         = 1;`, "number 1, v1 has boolean true"},
		{"a missing line of a script", "en/index-full", "let _activeAgent = null;", "", "script"},
		{"null instead of an empty list", "en/index-empty", "let _allMiddlewares        = [];", "let _allMiddlewares        = null;", "v1 has"},
		{"another route", "en/index-full", `\"priority\"`, `\"Priority\"`, "JSON.parse"},
		{"a missing translation", "de/signin", `"locale": "de"`, `"locale": "en"`, "JSON"},
		{"a token less", "en/signin", strings.Repeat("ab", 15) + `">`, `">`, "attribute value"},
		{"an asset version less", "en/signin", "?v=" + c.AssetVersion, "?v=", "attribute"},
		{"another style", "en/index-full", "html.tm-hide-lang .nav-lang-picker", "html.tm-hide-lang .nav-lang", "<style>"},
		{"no doctype", "en/signin", "<!DOCTYPE html>", "", "v1 has"},
		{"something after the end", "en/signin", "</html>", "</html><p>", "after the end"},
		{"something before the end", "en/signin", "</html>", "", "the page ends"},
		{"a comment", "en/signin", "<body", "<!-- x --><body", "Comment"},
	} {
		page := pageOf(t, c, d.page)
		if !strings.Contains(page, d.old) {
			if !strings.Contains(page, html.UnescapeString(d.old)) {
				t.Errorf("%s: %s has no %s", d.name, d.page, d.old)
				continue
			}
			d.old, d.new = html.UnescapeString(d.old), html.UnescapeString(d.new)
		}
		got := js.Compare(page, strings.Replace(page, d.old, d.new, 1), 3)
		if len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), d.want) {
			t.Errorf("%s: %q", d.name, got)
		}
	}
}

func TestEveryPartOfAPageCounts(t *testing.T) {
	c, js := Load(t), NewScripts(t)
	for _, name := range []string{"en/index-full", "index/hostile", "fa/signin-hint", "en/code", "en/forced", "en/setup", "en/reset-code"} {
		page := pageOf(t, c, name)
		parts, err := pieces(page)
		if err != nil {
			t.Fatal(err)
		}
		tried, step := 0, max(1, len(parts)/90)
		for i := 0; i < len(parts); i += step {
			for what, other := range damaged(parts, i) {
				tried++
				if got := js.Compare(page, other, 1); len(got) != 1 {
					t.Errorf("%s: %s at %s was not noticed", name, what, parts[i].where)
				}
			}
		}
		if tried < 100 {
			t.Errorf("%s: only %d changes tried", name, tried)
		}
	}
}

func render(parts []piece) string {
	var b strings.Builder
	for _, p := range parts {
		if p.code != "" || (p.token.Type == html.TextToken && strings.HasSuffix(p.where, "<style>")) {
			b.WriteString(p.token.Data)
			continue
		}
		b.WriteString(p.token.String())
	}
	return b.String()
}

func damaged(parts []piece, i int) map[string]string {
	with := func(change func(*html.Token)) string {
		p := parts[i]
		p.token.Attr = append([]html.Attribute(nil), p.token.Attr...)
		change(&p.token)
		return render(parts[:i]) + render([]piece{p}) + render(parts[i+1:])
	}
	out := map[string]string{"left out": render(parts[:i]) + render(parts[i+1:])}
	tok := parts[i].token
	switch tok.Type {
	case html.TextToken:
		switch parts[i].code {
		case "script":
			out["a statement more"] = with(func(k *html.Token) { k.Data += "\nx();" })
		case "json":
			out["a list around it"] = with(func(k *html.Token) { k.Data = "[" + k.Data + "]" })
		default:
			out["a letter more"] = with(func(k *html.Token) { k.Data += "x" })
		}
	case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
		out["another tag"] = with(func(k *html.Token) { k.Data += "x" })
	}
	for n, a := range tok.Attr {
		out[a.Key+" left out"] = with(func(k *html.Token) { k.Attr = append(k.Attr[:n:n], k.Attr[n+1:]...) })
		more := "x"
		if strings.HasPrefix(a.Key, "on") {
			more = ";x()"
		}
		out[a.Key+" changed"] = with(func(k *html.Token) { k.Attr[n].Val += more })
	}
	return out
}

func TestScriptsAreComparedByValue(t *testing.T) {
	js := NewScripts(t)
	for _, c := range []struct {
		kind, a, b string
		same       bool
	}{
		{"script", `f(9007199254740993)`, `f(9007199254740992)`, false},
		{"script", `f(1.0)`, `f(1)`, true},
		{"script", `f(0)`, `f(-0)`, false},
		{"script", `f(null)`, `f(undefined)`, false},
		{"script", `f(/a/g)`, `f(/a/i)`, false},
		{"script", `f("/a/g")`, `f(/a/g)`, false},
		{"script", `f({a: 1, b: 2})`, `f({b: 2, a: 1})`, false},
		{"script", "f(`a${b}`)", "f(`a${c}`)", false},
		{"script", "f(`a`)", "f(`b`)", false},
		{"script", `let a = 1`, `var a = 1`, false},
		{"script", `a == b`, `a === b`, false},
		{"script", `f([1])`, `f([1, 2])`, false},
		{"script", `JSON.parse("{\"a\": 1}")`, `JSON.parse('{"a":1.0}')`, true},
		{"script", `JSON.parse("{\"a\": 1}")`, `JSON.parse('{"a":"1"}')`, false},
		{"script", `JSON.parse("{\"a\": 1}")`, `JSON.parse('{"a":2}')`, false},
		{"script", `JSON.parse("[1")`, `JSON.parse('[2')`, false},
		{"script", `JSON.stringify("[1]")`, `JSON.stringify("[ 1]")`, false},
		{"handler", `return f(1)`, `return f(1);`, true},
		{"handler", `return f(1)`, `f(1)`, false},
		{"script", `return 1`, `return 2`, false},
		{"json", `{"a": 9007199254740993}`, `{"a":9007199254740992}`, false},
		{"json", `{"a": 1.0, "b": "é"}`, `{"a":1,"b":"\u00e9"}`, true},
		{"json", `{"a": 1, "b": 2}`, `{"b": 2, "a": 1}`, false},
		{"json", `[true]`, `["true"]`, false},
		{"json", `[1]`, `["1"]`, false},
		{"json", `[null]`, `[]`, false},
		{"json", `[1]`, `[1`, false},
		{"", `{"a": 1}`, `{"a":1}`, false},
	} {
		if got := js.sameCode(c.kind, c.a, c.b); (len(got) == 0) != c.same {
			t.Errorf("%s %s and %s: %q", c.kind, c.a, c.b, got)
		}
	}
	if d := js.Compare(`<p data-x='{"a": 1}' title='{"a": 1}'>`, `<p data-x='{"a":1}' title='{"a":1}'>`, 5); len(d) != 1 || !strings.Contains(d[0], "title") {
		t.Errorf("only data attributes hold JSON: %q", d)
	}
	if d := js.Compare(`<p>`+strings.Repeat("<b a=1>", 9), `<p>`+strings.Repeat("<b a=2>", 9), 4); len(d) != 4 {
		t.Errorf("%d differences shown", len(d))
	}
	if d := js.Compare(`<script type="text/x">a = 1</script>`, `<script type="text/x">a=1</script>`, 5); len(d) != 1 {
		t.Errorf("a block that is no script: %q", d)
	}
	for _, c := range [][3]string{
		{"<p a=1 b=2>", "<p b=2 a=1>", "attribute b, v1 has a"},
		{"<p a=1>", "<p b=1>", "attribute b, v1 has a"},
		{"<p a=1 b=2>", "<p a=1>", "attribute b is missing"},
		{"<p a=1>", "<p a=1 b=2>", "attribute b="},
	} {
		if d := js.Compare(c[0], c[1], 5); len(d) != 1 || !strings.Contains(d[0], c[2]) {
			t.Errorf("%s and %s: %q", c[0], c[1], d)
		}
	}
}
