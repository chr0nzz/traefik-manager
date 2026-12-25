package pages

import (
	"bytes"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

type tokens struct{}

func (tokens) TokenHex(int) string { return "made" }

type serve func(c *gate.Call) gate.Reply

func (serve) Prepare(*gate.Call) bool         { return true }
func (serve) Limits(*gate.Call) []*gate.Limit { return nil }
func (s serve) Serve(c *gate.Call) gate.Reply { return s(c) }

func ask(t *testing.T, view serve) (*http.Response, string, string) {
	t.Helper()
	var logs bytes.Buffer
	dir := t.TempDir()
	g, err := gate.New(gate.Config{AppDir: dir, SecretKey: []byte("k"), LocaleDir: localetest.Dir(t), Error: log.New(&logs, "", 0),
		Getenv: func(k string) string {
			return map[string]string{"SETTINGS_PATH": filepath.Join(dir, "manager.yml"), "AUTH_ENABLED": "false"}[k]
		},
		Rates: &auth.RateStore{ConfigDir: dir}, Handlers: map[string]gate.Handler{"index": view}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	return w.Result(), w.Body.String(), logs.String()
}

func TestAPageThatFailsIsAPlainError(t *testing.T) {
	p := &Pages{Random: tokens{}}
	res, body, logs := ask(t, func(c *gate.Call) gate.Reply {
		page := Index{Common: p.Common(c, nil), Apps: []any{map[string]any{"priority": math.Inf(1), "secret": "hunter2"}}}
		return p.Reply(c, page)
	})
	if res.StatusCode != 500 || strings.Contains(body, "Traefik") || !strings.Contains(body, "<h1>Internal Server Error</h1>") {
		t.Errorf("%d %.200s", res.StatusCode, body)
	}
	if !strings.Contains(logs, "The page / could not be made") || strings.Contains(logs, "hunter2") {
		t.Errorf("log %q", logs)
	}
}

func TestEveryTemplateIsParsedAndEscaped(t *testing.T) {
	set, err := parse(files, i18n.Null)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	fs.WalkDir(files, "templates", func(path string, d fs.DirEntry, err error) error {
		if d.IsDir() {
			return err
		}
		seen++
		if name := strings.TrimPrefix(path, "templates/"); set.Lookup(name) == nil {
			t.Errorf("no template %s", name)
		}
		return err
	})
	if seen < 37 {
		t.Errorf("%d templates", seen)
	}
	for _, part := range []string{"index.html#confirm_word", "tabs/tab_static.html#backups_link", "modals/route_modal.html#streaming_transport",
		"modals/trusted_ips_modal.html#ip_diag_link"} {
		found := false
		for _, name := range entries(set) {
			found = found || name == part
		}
		if !found {
			t.Errorf("%s is not escaped before the first request", part)
		}
	}
}

func TestATemplateThatCannotBeEscapedIsNotKept(t *testing.T) {
	good := `{{define "index.html"}}<p>{{.}}</p>{{end}}{{define "login.html"}}{{end}}`
	for source, ok := range map[string]bool{
		good: true,
		good + `{{define "index.html#x"}}<a href="{{if .}}"{{end}}>{{end}}`:                             false,
		`{{define "index.html"}}<script>{{if .}}'{{end}}</script>{{end}}{{define "login.html"}}{{end}}`: false,
		`{{define "index.html"}}{{unknown .}}{{end}}`:                                                   false,
	} {
		if _, err := parse(fstest.MapFS{"templates/a.html": {Data: []byte(source)}}, i18n.Null); (err == nil) != ok {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestJSONTexts(t *testing.T) {
	inner, err := toJSON(map[string]any{"b": "</a>", "a": 1})
	if err != nil || inner != `{"a":1,"b":"</a>"}` {
		t.Errorf("%s %v", inner, err)
	}
	outer, err := toJSON(inner)
	if err != nil || outer != `"{\"a\":1,\"b\":\"</a>\"}"` {
		t.Errorf("%s %v", outer, err)
	}
	if v, err := toJSON(math.NaN()); err == nil {
		t.Errorf("not a number gives %s", v)
	}
}

func TestSmallFunctions(t *testing.T) {
	for region, want := range map[string]string{"CA": "🇨🇦", " de ": "🇩🇪", "": "", "ABC": "", "4X": "", "é": ""} {
		if got := flag(region); got != want {
			t.Errorf("flag %q: %q", region, got)
		}
	}
	options := []i18n.LanguageOption{{Tag: "en"}, {Tag: "fr"}}
	if pick(options, "fr") != &options[1] || pick(options, "") != nil || strings.Join(tags(options), " ") != "en fr" {
		t.Error("languages")
	}
	for _, bad := range [][]any{{"x"}, {1, "x"}} {
		if v, err := arguments(nil, bad...); err == nil {
			t.Errorf("%v gives %v", bad, v)
		}
	}
	c := Common{scriptRoot: "/tm/fr", BasePath: "/tm", path: "/login", query: "lang=de&next=%2Fx"}
	if got, err := c.URLFor("login_otp"); err != nil || got != "/tm/fr/login/otp" {
		t.Errorf("%s %v", got, err)
	}
	if got, err := c.URLFor("static", "icons/a.png"); err != nil || got != "/tm/fr/static/icons/a.png" {
		t.Errorf("%s %v", got, err)
	}
	for _, endpoint := range []string{"nothing", "static"} {
		if got, err := c.URLFor(endpoint); err == nil {
			t.Errorf("%s: %s", endpoint, got)
		}
	}
	if got, err := c.URLFor("login", "x"); err == nil {
		t.Error(got)
	}
	if got := c.LanguageHref("nl"); got != "/tm/nl/login?next=%2Fx" {
		t.Error(got)
	}
}
