package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

var (
	docsFence = regexp.MustCompile("(?ms)^[ \t]*```([a-z]*)[^\n]*\n(.*?)^[ \t]*```")
	yamlKey   = regexp.MustCompile(`(?m)^\s*(?:-\s+)?([a-z_0-9]+):`)
	inlineKey = regexp.MustCompile("`([a-z_0-9]+): [^`]*`")
)

var settingsPages = map[string]int{"manager-yml.md": 20, "reset-password.md": 1, "faq.md": 1}

func docsStore(t *testing.T, text string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manager.yml")
	if text != "" {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	none := func(string) (string, bool) { return "", false }
	return &Store{Path: path, Env: none, Secrets: &auth.Secrets{ConfigDir: filepath.Dir(path), Getenv: func(string) string { return "" }}}
}

func repoText(t *testing.T, parts ...string) string {
	t.Helper()
	blob, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return string(blob)
}

func written(t *testing.T, s *Store) map[string]any {
	t.Helper()
	if err := s.Update(Changes{}); err != nil {
		t.Fatal(err)
	}
	return jsonMap(t, content(t, s.Path))
}

func jsonMap(t *testing.T, text string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v in\n%s", err, text)
	}
	return out
}

func shownAs(want, got any) bool {
	switch w := want.(type) {
	case string:
		if strings.HasSuffix(w, "...") && strings.HasPrefix(w, "gAAAA") {
			return got == ""
		}
	case map[string]any:
		g, ok := got.(map[string]any)
		for k, v := range w {
			ok = ok && shownAs(v, g[k])
		}
		return ok
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !shownAs(w[i], g[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(want, got)
}

func knownSettings(t *testing.T) map[string]any {
	t.Helper()
	known := written(t, docsStore(t, ""))
	known["oidc_allow_http"], known["crowdsec_read_timeout"] = false, ""
	return known
}

func TestSettingsInTheDocsAreJSONThatLoads(t *testing.T) {
	known := knownSettings(t)
	for page, least := range settingsPages {
		found := 0
		for _, m := range docsFence.FindAllStringSubmatch(repoText(t, "docs", page), -1) {
			if m[1] != "json" {
				continue
			}
			text := strings.TrimSpace(m[2])
			if !strings.HasPrefix(text, "{") {
				text = "{" + strings.TrimSuffix(text, ",") + "}"
			}
			found++
			want := jsonMap(t, text)
			s := docsStore(t, text)
			if _, unreadable := s.LoadState(); unreadable != "" {
				t.Fatalf("%s: %s\n%s", page, unreadable, text)
			}
			got := written(t, s)
			for key, value := range want {
				if _, ok := known[key]; !ok {
					t.Errorf("%s: nothing reads %s", page, key)
				} else if !shownAs(value, got[key]) {
					t.Errorf("%s: %s is %v, the program has %v", page, key, value, got[key])
				}
			}
		}
		if found < least {
			t.Errorf("%s: %d examples of settings, expected %d or more", page, found, least)
		}
	}
}

func TestNoPageShowsSettingsAsYAML(t *testing.T) {
	known := knownSettings(t)
	pages, err := filepath.Glob(filepath.Join("..", "..", "docs", "*.md"))
	if err != nil || len(pages) < 45 {
		t.Fatalf("%d pages, %v", len(pages), err)
	}
	for _, path := range pages {
		page := filepath.Base(path)
		if page == "upgrade-v2.md" || page == "tm-cli.md" {
			continue
		}
		text := repoText(t, "docs", page)
		var keys []string
		for _, m := range docsFence.FindAllStringSubmatch(text, -1) {
			if m[1] == "yaml" || m[1] == "yml" {
				for _, k := range yamlKey.FindAllStringSubmatch(m[2], -1) {
					keys = append(keys, k[1])
				}
			}
		}
		for _, k := range inlineKey.FindAllStringSubmatch(text, -1) {
			keys = append(keys, k[1])
		}
		for _, key := range keys {
			_, ours := known[key]
			if ours && strings.Contains(key, "_") && !(page == "manager-yml.md" && key == "default_theme") {
				t.Errorf("%s shows %s as YAML", page, key)
			}
		}
	}
}

func TestTheSampleFileIsWhatANewInstallWrites(t *testing.T) {
	sample := repoText(t, "manager.yml")
	s := docsStore(t, "")
	if err := s.Update(Changes{}); err != nil {
		t.Fatal(err)
	}
	if sample != content(t, s.Path) {
		t.Fatalf("manager.yml in the repository is not what the program writes:\n%s", content(t, s.Path))
	}
	if !strings.Contains(repoText(t, "docs", "manager-yml.md"), "```json\n"+sample+"```") {
		t.Fatal("the example in docs/manager-yml.md is not the file manager.yml of the repository")
	}
}

func TestEveryWrittenSettingIsInTheReference(t *testing.T) {
	page := repoText(t, "docs", "manager-yml.md")
	rest := page[strings.Index(page, "## Connection"):]
	for key, value := range written(t, docsStore(t, "")) {
		if !strings.Contains(rest, "`"+key+"`") {
			t.Errorf("docs/manager-yml.md does not explain %s", key)
		}
		if key == "visible_tabs" {
			for tab := range value.(map[string]any) {
				if !strings.Contains(rest, "| `"+tab+"` |") {
					t.Errorf("docs/manager-yml.md does not name the tab %s", tab)
				}
			}
		}
	}
	for _, list := range [][]string{uiPrefBools, uiPrefViews, uiPrefLines} {
		for _, key := range list {
			if !strings.Contains(rest, "`"+key+"`") {
				t.Errorf("docs/manager-yml.md does not name %s", key)
			}
		}
	}
}

func TestTheHandEditsOfTheReferenceAreRead(t *testing.T) {
	sample := repoText(t, "manager.yml")
	line := `  "default_theme": "dark",`
	for name, text := range map[string]string{
		"missing comma":    strings.Replace(sample, line, `  "default_theme": "light"`, 1),
		"comma at the end": strings.Replace(strings.Replace(sample, "\n  ]\n}", "\n  ],\n}", 1), "dark", "light", 1),
		"note":             strings.Replace(sample, line, "  # note\n"+`  "default_theme": "light",`, 1),
		"YAML line":        strings.Replace(sample, line, "  default_theme: light", 1),
		"after the brace":  sample + "default_theme: light\n",
	} {
		s := docsStore(t, text)
		if out, unreadable := s.LoadState(); unreadable != "" || get(out, "default_theme", "") != "light" {
			t.Errorf("%s: %q %v", name, unreadable, get(out, "default_theme", ""))
		}
	}
	for name, text := range map[string]string{
		"twice":             strings.Replace(sample, line, line+"\n"+line, 1),
		"no quote in front": strings.Replace(sample, line, `  default_theme": "light",`, 1),
		"missing quote":     strings.Replace(sample, line, `  "default_theme: "dark",`, 1),
		"value quote":       strings.Replace(sample, line, `  "default_theme": "dark,`, 1),
		"cut":               string(bytes.TrimRight([]byte(sample), "]}\n ")),
	} {
		if _, unreadable := docsStore(t, text).LoadState(); unreadable == "" {
			t.Errorf("%s: read", name)
		}
	}
}
