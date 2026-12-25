package i18n_test

import (
	"encoding/json"
	"html/template"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/i18n/pagetext"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

type v1Answers struct {
	Tags     []string              `json:"tags"`
	Options  []i18n.LanguageOption `json:"options"`
	Counts   []int64               `json:"counts"`
	Messages []struct {
		Ctx    *string        `json:"ctx"`
		ID     string         `json:"id"`
		Plural *string        `json:"plural"`
		Values map[string]any `json:"values"`
	} `json:"messages"`
	Languages map[string]struct {
		Dir    string            `json:"dir"`
		Client json.RawMessage   `json:"client"`
		Texts  []json.RawMessage `json:"texts"`
		Pages  []*string         `json:"pages"`
	} `json:"languages"`
}

func askV1(t *testing.T, dir string) v1Answers {
	t.Helper()
	python := os.Getenv("TM_PYTHON")
	if python == "" {
		python = "python3"
	}
	root := localetest.Root(t)
	if out, err := exec.Command(python, "-I", "-c", "import flask_babel").CombinedOutput(); err != nil {
		if os.Getenv("TM_PYTHON") != "" {
			t.Fatalf("%v: %s", err, out)
		}
		t.Skip("no Python with the requirements of v1")
	}
	answers := filepath.Join(t.TempDir(), "v1.json")
	cmd := exec.Command(python, "-I", filepath.Join(root, "internal", "i18n", "testdata", "v1.py"), dir, answers)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	raw, err := os.ReadFile(answers)
	if err != nil {
		t.Fatal(err)
	}
	var v v1Answers
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTheCataloguesOfTheRepositoryReadLikeV1(t *testing.T) {
	dir := filepath.Join(localetest.Root(t), "locale")
	compareWithV1(t, dir, askV1(t, dir))
}

func TestTheFrozenCataloguesReadLikeV1(t *testing.T) {
	dir := localetest.Dir(t)
	compareWithV1(t, dir, askV1(t, dir))
}

func compareWithV1(t *testing.T, dir string, v v1Answers) {
	c := i18n.Load(dir)
	if !reflect.DeepEqual(c.Tags(), v.Tags) || len(v.Tags) < 16 {
		t.Fatalf("languages %v want %v", c.Tags(), v.Tags)
	}
	if !reflect.DeepEqual(c.LanguageOptions(), v.Options) {
		t.Errorf("menu %v want %v", c.LanguageOptions(), v.Options)
	}
	texts, pages, browser, translated := 0, 0, 0, 0
	for _, tag := range v.Tags {
		want := v.Languages[tag]
		if got := i18n.Direction(tag); got != want.Dir {
			t.Errorf("%s: direction %s want %s", tag, got, want.Dir)
		}
		client, err := json.Marshal(c.ClientCatalog(tag))
		if err != nil {
			t.Fatal(err)
		}
		var gotClient, wantClient map[string]any
		json.Unmarshal(client, &gotClient)
		json.Unmarshal(want.Client, &wantClient)
		if !reflect.DeepEqual(gotClient, wantClient) {
			t.Errorf("%s: the browser catalogue differs from v1", tag)
		}
		browser += len(wantClient["messages"].(map[string]any))
		tr := c.For(tag)
		funcs := pagetext.Funcs(tr)
		show := funcs["t"].(func(string, ...any) (template.HTML, error))
		showIn := funcs["tp"].(func(string, string, ...any) (template.HTML, error))
		for i, m := range v.Messages {
			if m.Plural != nil {
				var forms []string
				json.Unmarshal(want.Texts[i], &forms)
				for k, n := range v.Counts {
					var got string
					if m.Ctx != nil {
						got, err = tr.NPGettext(*m.Ctx, m.ID, *m.Plural, n)
					} else {
						got, err = tr.NGettext(m.ID, *m.Plural, n)
					}
					if err != nil || got != forms[k] {
						t.Errorf("%s %q %d: %q want %q (%v)", tag, m.ID, n, got, forms[k], err)
					}
					texts++
				}
				continue
			}
			var text string
			json.Unmarshal(want.Texts[i], &text)
			got := tr.Gettext(m.ID)
			if m.Ctx != nil {
				got = tr.PGettext(*m.Ctx, m.ID)
			}
			if got != text {
				t.Errorf("%s %q: %q want %q", tag, m.ID, got, text)
			}
			if text != m.ID {
				translated++
			}
			texts++
			if want.Pages[i] == nil {
				continue
			}
			values := pageValues(m.ID, m.Values)
			var page template.HTML
			if m.Ctx != nil {
				page, err = showIn(*m.Ctx, m.ID, values...)
			} else {
				page, err = show(m.ID, values...)
			}
			if err != nil || string(page) != *want.Pages[i] {
				t.Errorf("%s %q in a page: %q want %q (%v)", tag, m.ID, page, *want.Pages[i], err)
			}
			pages++
		}
	}
	if texts < 60000 || pages < 50000 || browser < 10000 || translated < 40000 {
		t.Errorf("only %d texts, %d in pages, %d browser texts, %d translated", texts, pages, browser, translated)
	}
	t.Logf("%d languages, %d messages, %d texts, %d in pages, %d browser texts, %d translated",
		len(v.Tags), len(v.Messages), texts, pages, browser, translated)
}

func pageValues(id string, values map[string]any) []any {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return firstUse(id, names[i]) < firstUse(id, names[j]) })
	var out []any
	for i, name := range names {
		value := values[name]
		if _, isText := value.(string); isText && i == 0 {
			value = template.HTML("<i>x</i>")
		}
		if n, isNumber := value.(float64); isNumber && n == float64(int64(n)) {
			value = int64(n)
		}
		out = append(out, name, value)
	}
	return out
}

func firstUse(id, name string) int { return strings.Index(id, "%("+name+")") }
