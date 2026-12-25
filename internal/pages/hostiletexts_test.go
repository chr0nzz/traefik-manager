package pages

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

var (
	poText = regexp.MustCompile(`(?m)^(msgid|msgid_plural) ((?:"[^\n]*"\n?)+)`)
	holder = regexp.MustCompile(`%\([a-z_]+\)[sd]|\{[a-z_]+\}`)
)

func translated(t *testing.T, frozen, before, after string) *i18n.Catalogs {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(frozen, "messages.pot"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	out.WriteString("msgid \"\"\nmsgstr \"\"\n\"Language: fr\\n\"\n\"Content-Type: text/plain; charset=utf-8\\n\"\n\"Plural-Forms: nplurals=2; plural=(n > 1);\\n\"\n\n")
	for _, entry := range strings.Split(string(raw), "\n\n")[1:] {
		ids := poText.FindAllStringSubmatch(entry+"\n", -1)
		if len(ids) == 0 || strings.TrimSpace(ids[0][2]) == `""` {
			continue
		}
		for _, line := range strings.Split(entry, "\n") {
			if strings.HasPrefix(line, "msgstr") {
				break
			}
			out.WriteString(line + "\n")
		}
		text := `"` + before + strings.Join(holder.FindAllString(ids[len(ids)-1][2], -1), " ") + after + `"` + "\n"
		if len(ids) == 2 {
			out.WriteString("msgstr[0] " + text + "msgstr[1] " + text + "\n")
		} else {
			out.WriteString("msgstr " + text + "\n")
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fr", "LC_MESSAGES", "messages.po")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(out.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "LINGUAS"), []byte("fr\n"), 0o644)
	return i18n.Load(dir)
}

func TestTranslationsStayText(t *testing.T) {
	frozen := localetest.Dir(t)
	render := func(before, after string) map[string]string {
		cats, p := translated(t, frozen, before, after), &Pages{}
		common := p.common(cats, place{tag: "fr", path: "/"})
		pages := signedOutPages(common, "plain")
		pages["index"] = fullIndex(common, "plain")
		out := map[string]string{}
		for name, page := range pages {
			body, err := p.Render(cats, page)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(body)
		}
		return out
	}
	want := render("harmless ", " words")
	for _, text := range []string{`<img src=x onerror=alert(1)>`, `</script><script>alert(1)</script>`, `\"><svg onload=alert(1)>`, `' onclick='alert(1)`} {
		for name, page := range render(text, "") {
			if !strings.Contains(want[name], "harmless") || !strings.Contains(page, "alert(1)") {
				t.Errorf("%s holds no translation", name)
			}
			a, b := shape(t, want[name]), shape(t, page)
			if len(a) != len(b) {
				t.Errorf("%s with %q: %d tags instead of %d", name, text, len(b), len(a))
				continue
			}
			for i := range a {
				if a[i] != b[i] {
					t.Errorf("%s with %q: tag %s instead of %s", name, text, b[i], a[i])
					break
				}
			}
		}
	}
}
