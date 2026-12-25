package i18n

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

type vectors struct {
	Compiled []string `json:"compiled"`
	Tags     []string `json:"tags"`
	Catalogs map[string]struct {
		Dir     string            `json:"dir"`
		Client  string            `json:"client"`
		SHA256  string            `json:"sha256"`
		Count   int               `json:"count"`
		Strings map[string]string `json:"strings"`
	} `json:"catalogs"`
	Hrefs []struct {
		Tag   string `json:"tag"`
		Base  string `json:"base"`
		Path  string `json:"path"`
		Query string `json:"query"`
		Href  string `json:"href"`
	} `json:"hrefs"`
	Resolve []struct {
		Accept string  `json:"accept"`
		Saved  string  `json:"saved"`
		Lang   *string `json:"lang"`
		APIKey bool    `json:"apikey"`
		URL    *string `json:"url"`
		Tag    string  `json:"tag"`
	} `json:"resolve"`
}

func loadVectors(t *testing.T) vectors {
	raw, err := os.ReadFile(filepath.Join("testdata", "python.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMatchesPython(t *testing.T) {
	v := loadVectors(t)
	c := Load(localetest.Dir(t))
	if strings.Join(c.Tags(), ",") != strings.Join(v.Tags, ",") {
		t.Fatalf("tags %v want %v", c.Tags(), v.Tags)
	}
	for tag, want := range v.Catalogs {
		var items []string
		if cat := c.For(tag).cat; cat != nil {
			for k, s := range cat.singular {
				if !strings.Contains(k, "\x04") {
					items = append(items, k+"\x00"+s)
				}
			}
		}
		sort.Strings(items)
		sum := sha256.Sum256([]byte(strings.Join(items, "\x01")))
		if len(items) != want.Count || hex.EncodeToString(sum[:]) != want.SHA256 {
			t.Errorf("%s: %d entries, digest differs (want %d)", tag, len(items), want.Count)
		}
		var client map[string]any
		raw, _ := json.Marshal(c.ClientCatalog(tag))
		json.Unmarshal(raw, &client)
		var b strings.Builder
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.Encode(client)
		browser := sha256.Sum256([]byte(strings.TrimSuffix(b.String(), "\n")))
		if hex.EncodeToString(browser[:]) != want.Client || Direction(tag) != want.Dir {
			t.Errorf("%s: browser catalogue or direction %s differs", tag, Direction(tag))
		}
		for id, s := range want.Strings {
			if got := c.Gettext(tag, id); got != s {
				t.Errorf("%s %q: %q want %q", tag, id, got, s)
			}
		}
	}
	for _, r := range v.Resolve {
		req := Request{AcceptLanguage: r.Accept, Saved: c.Normalize(r.Saved), APIKey: r.APIKey}
		if r.Lang != nil {
			req.HasLangArg, req.LangArg = true, *r.Lang
		}
		if r.URL != nil {
			req.URLLocale = *r.URL
		}
		if got := c.Resolve(req); got != r.Tag {
			t.Errorf("%+v: %s want %s", r, got, r.Tag)
		}
	}
}

func TestLanguageHrefMatchesPython(t *testing.T) {
	v := loadVectors(t)
	if len(v.Hrefs) < 100 {
		t.Fatalf("only %d addresses", len(v.Hrefs))
	}
	for _, h := range v.Hrefs {
		if got := LanguageHref(h.Tag, h.Base, h.Path, h.Query); got != h.Href {
			t.Errorf("%q %q %q %q: %q want %q", h.Tag, h.Base, h.Path, h.Query, got, h.Href)
		}
	}
}

func TestNoCatalogs(t *testing.T) {
	c := Load(t.TempDir())
	if strings.Join(c.Tags(), ",") != "en" || c.Gettext("de", "Not authenticated") != "Not authenticated" {
		t.Fatal("empty locale dir")
	}
	if cat := c.ClientCatalog("de"); cat.Locale != "en" || len(cat.Messages) != 0 || cat.Plural["one"] != 0 || cat.Plural["other"] != 1 {
		t.Fatalf("%+v", cat)
	}
	if c.Resolve(Request{AcceptLanguage: "de"}) != "en" {
		t.Fatal("resolve without catalogs")
	}
}

func TestPOParser(t *testing.T) {
	src := `msgid ""
msgstr ""
"Language: de\n"

#, fuzzy
msgid "Fuzzy"
msgstr "Unscharf"

msgid "Plain"
msgstr "Einfach"

msgid "Multi"
"line"
msgstr ""
"Mehr"
"zeilig \"q\"\n"

msgctxt "ctx"
msgid "Plain"
msgstr "Kontext"

msgid "Empty"
msgstr ""

msgid "One"
msgid_plural "Many"
msgstr[0] "Eins"
msgstr[1] "Viele"

#~ msgid "Old"
#~ msgstr "Alt"

#: app.py:1
#, python-format
msgid "Last %(n)s"
msgstr "Letzte %(n)s"
`
	cat, err := parseCatalog(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	m := cat.singular
	if m["ctx\x04Plain"] != "Kontext" || cat.header != "Language: de\n" || cat.plural["One"][1] != "Viele" {
		t.Fatalf("%q %q", m, cat.header)
	}
	delete(m, "ctx\x04Plain")
	want := map[string]string{"Plain": "Einfach", "Multiline": "Mehrzeilig \"q\"\n", "Last %(n)s": "Letzte %(n)s"}
	if len(m) != len(want) {
		t.Fatalf("%q", m)
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%q: %q", k, m[k])
		}
	}
}

func TestBrowserCatalogue(t *testing.T) {
	write := func(pot string) *Catalogs {
		dir := t.TempDir()
		folder := filepath.Join(dir, "ru", "LC_MESSAGES")
		os.MkdirAll(folder, 0o755)
		os.WriteFile(filepath.Join(dir, "LINGUAS"), []byte("ru\nde\n"), 0o644)
		if pot != "" {
			os.WriteFile(filepath.Join(dir, "messages.pot"), []byte(pot), 0o644)
		}
		os.WriteFile(filepath.Join(folder, "messages.po"), []byte(`msgid ""
msgstr "Plural-Forms: nplurals=3; plural=(n==1 ? 0 : n<5 ? 1 : 2);\n"

msgid "Server only"
msgstr "s"

msgctxt "menu"
msgid "Save"
msgstr "m"

msgid "row"
msgid_plural "rows"
msgstr[0] "a"
msgstr[1] "b"
msgstr[2] "c"

msgid "day"
msgid_plural "days"
msgstr[0] ""
msgstr[1] ""
msgstr[2] ""
`), 0o644)
		return Load(dir)
	}
	const pot = `msgid ""
msgstr ""

msgid "Server only"
msgstr ""

#. Used in the browser
msgctxt "menu"
msgid "Save"
msgstr ""

#. Used in the browser
msgid "row"
msgid_plural "rows"
msgstr[0] ""
msgstr[1] ""

#. Used in the browser
msgid "day"
msgid_plural "days"
msgstr[0] ""
msgstr[1] ""
`
	c := write(pot)
	if tags := strings.Join(c.Tags(), " "); tags != "en ru" {
		t.Errorf("languages %s: a language needs its .po file and nothing else", tags)
	}
	got, _ := json.Marshal(c.ClientCatalog("ru"))
	want := `{"locale":"ru","plural":{"few":1,"many":1,"one":0},"messages":{"menu\u0004Save":"m","row":["a","b","c"]}}`
	var g, w any
	json.Unmarshal(got, &g)
	json.Unmarshal([]byte(want), &w)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s", got)
	}
	if c.ClientCatalog("ru") != c.ClientCatalog("ru") {
		t.Error("the catalogue is built more than once")
	}
	if n := len(write("").ClientCatalog("ru").Messages); n != 4 {
		t.Errorf("%d texts without messages.pot, v1 sends all 4", n)
	}
}
