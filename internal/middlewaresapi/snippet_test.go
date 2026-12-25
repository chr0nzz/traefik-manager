package middlewaresapi

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type snippetCases struct {
	Saves []struct {
		Text, Proto, Message string
		Status               int
		Stored               map[string]string
	}
	Installs []struct {
		Static, Middleware, Error string
		Status                    int
		Plugins, Middlewares      *string
		Changed                   bool
	}
}

func loadSnippets(t *testing.T) snippetCases {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "snippets.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v snippetCases
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func canon(t *testing.T, text string) string {
	t.Helper()
	doc, err := ownfile.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%#v", traefikapi.Plain(doc.Value))
}

func asStored(t *testing.T, v any) string {
	t.Helper()
	b, err := ownfile.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return canon(t, string(b))
}

func orNull(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func english(s *i18n.Spec) string {
	if s == nil {
		return ""
	}
	return i18n.Render(s, i18n.Null)
}

func TestMiddlewareBodyLikeV1(t *testing.T) {
	stored, left := 0, 0
	for _, c := range loadSnippets(t).Saves {
		if c.Text == "" {
			continue
		}
		body, proto, problem, err := routes.MiddlewareBody(c.Text, c.Proto)
		invalid := strings.HasPrefix(c.Message, "Invalid YAML: ")
		switch {
		case err != nil:
			if !invalid {
				left++
			}
		case invalid:
			t.Errorf("%q: read, v1 says %s", c.Text, c.Message)
		case c.Status != 200:
			if english(problem) != c.Message {
				t.Errorf("%q in %s: %q, v1 %q", c.Text, c.Proto, english(problem), c.Message)
			}
		case problem != nil:
			t.Errorf("%q in %s: %q, v1 stores it", c.Text, c.Proto, english(problem))
		default:
			stored++
			if got, want := fmt.Sprintf("%#v", routes.Plain(body)), canon(t, c.Stored[proto]); got != want || len(c.Stored) != 1 {
				t.Errorf("%q in %s:\n got %s\nwant %s", c.Text, proto, got, want)
			}
		}
	}
	if stored < 180 || left > 280 {
		t.Errorf("%d stored, %d left to v1", stored, left)
	}
}

func entryLikeV1(e PluginEntry) yamlrt.Map {
	module, _ := e.Data.Get("moduleName")
	version, _ := e.Data.Get("version")
	out := yamlrt.Map{{Key: "moduleName", Value: module}, {Key: "version", Value: version}}
	for i := range out {
		if _, sent := e.Data.Get(out[i].Key); !sent {
			out[i].Value = ""
		}
	}
	for _, it := range e.Data {
		if (it.Key == "settings" || it.Key == "hash") && settings.Truthy(it.Value) {
			out = append(out, it)
		}
	}
	return out
}

func TestInstallSnippetsLikeV1(t *testing.T) {
	stored, more := 0, 0
	for _, c := range loadSnippets(t).Installs {
		got, problem := ReadInstall(c.Static, c.Middleware)
		text := english(problem)
		invalid := func(prefix string) bool {
			return strings.Contains(c.Error, prefix) && strings.HasPrefix(text, prefix)
		}
		switch {
		case c.Changed:
			if problem == nil || got != nil {
				t.Errorf("%q %q was accepted", c.Static, c.Middleware)
			}
		case invalid("Invalid static config YAML: "), strings.HasPrefix(c.Error, "Plugin saved but") && strings.HasPrefix(text, "Invalid YAML: "):
		case strings.HasPrefix(c.Error, "Invalid static config YAML: "):
			more++
		case c.Status != 200:
			if text != c.Error {
				t.Errorf("%q %q: %q, v1 %q", c.Static, c.Middleware, text, c.Error)
			}
		case problem != nil:
			t.Errorf("%q %q: %q, v1 stores it", c.Static, c.Middleware, text)
		default:
			stored++
			plugins, mws := yamlrt.Map{}, any(nil)
			for _, e := range got.Plugins {
				plugins = append(plugins, yamlrt.Item{Key: e.Name, Value: entryLikeV1(e)})
			}
			if got.Middlewares != nil {
				mws = got.Middlewares
			}
			if a, b := asStored(t, plugins), canon(t, orNull(c.Plugins)); a != b {
				t.Errorf("%q plugins:\n got %s\nwant %s", c.Static, a, b)
			}
			if a, b := asStored(t, mws), canon(t, orNull(c.Middlewares)); a != b {
				t.Errorf("%q middlewares:\n got %s\nwant %s", c.Middleware, a, b)
			}
		}
	}
	if stored < 150 || more > 20 {
		t.Errorf("%d installs compared, %d only Go reads", stored, more)
	}
}

func TestTemplatesAreFoundAtAnyDepth(t *testing.T) {
	deep := func(v any) yamlrt.Map {
		for range 50 {
			v = []any{yamlrt.Map{{Key: "k", Value: v}}}
		}
		return yamlrt.Map{{Key: "top", Value: v}}
	}
	for _, text := range []string{"{{ env \"X\" }}", "a{{", "}}b", "__TM_TEMPLATE_0__", "x__TM_USER_1__", "TM_USER_", "__TM_TPL_ab__"} {
		if !holdsTemplate(deep(text)) || !holdsTemplate(deep(yamlrt.Map{{Key: text, Value: nil}})) {
			t.Errorf("%q was missed", text)
		}
	}
	for _, text := range []string{"", "{", "{ {", "} }", "TM", "a}b{c"} {
		if holdsTemplate(deep(text)) || holdsTemplate(deep(yamlrt.Map{{Key: text, Value: text}})) {
			t.Errorf("%q was refused", text)
		}
	}
}

func TestSnippetErrorsNeverShowValues(t *testing.T) {
	const secret = "hunter2-lapi-key"
	good := "plugins: {p: {moduleName: m, version: v1}}\n"
	for _, body := range []string{"a: \"" + secret + "\n", "k: " + secret + "\nk: " + secret, "- " + secret, secret, "http: {middlewares: {m: " + secret + "}}", "{\"k\": \"" + secret + "\"\n b: 1}", "tcp: {a: " + secret + "}",
		"http: {middlewares: {m: {plugin: {p: {key: \"" + secret + " {{ x }}\"}}}}}", "http: {middlewares: {\"" + secret + "@x\": {a: 1}}}"} {
		for _, pair := range [][2]string{{good, body}, {body, ""}} {
			got, problem := ReadInstall(pair[0], pair[1])
			if problem == nil || got != nil || strings.Contains(english(problem), secret) {
				t.Errorf("%q: %v %q", body, got, english(problem))
			}
		}
	}
}

func TestSnippetsTheToleratingReaderRepairsAreRefused(t *testing.T) {
	for _, text := range []string{"{\n  \"a\": 1\n  b: 2\n}\n", "{\"a\": 1,\n}\nb: 2\n", "a: 1\n---\nb: 2\n", "a: 1\na: 2\n", "{\"a\": 1, \"a\": 2}"} {
		if _, err := ownfile.Parse([]byte(text)); err != nil {
			t.Errorf("%q: the store reads it: %v", text, err)
		}
		if m, err := readSnippet(text); err == nil {
			t.Errorf("%q was read as %v", text, m)
		}
	}
}

func TestAliasBombsAreRefused(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 12; i++ {
		b.WriteString("a" + string(rune('0'+i%10)) + "x" + strings.Repeat("y", i) + ": &a" + strings.Repeat("y", i) + " [")
		prev := "*a0"
		if i > 1 {
			prev = "*a" + strings.Repeat("y", i-1)
		}
		b.WriteString(strings.TrimSuffix(strings.Repeat(prev+", ", 10), ", ") + "]\n")
	}
	if m, err := readSnippet(b.String()); err == nil {
		t.Errorf("read %d keys", len(m))
	}
	if _, _, _, err := routes.MiddlewareBody(b.String(), "http"); err == nil {
		t.Error("the save reader took it")
	}
}

func TestSharedValuesInABodyGoToV1(t *testing.T) {
	for _, text := range []string{"a: &x {b: 1}\nc: *x\n", "a: &x [1]\nc: *x\n", "a: &x 1\n", "x: &x {b: 1}\nc: {<<: *x}\n"} {
		if body, _, _, err := routes.MiddlewareBody(text, "http"); err == nil {
			t.Errorf("%q was read as %v", text, routes.Plain(body))
		}
	}
}
