package settings

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestLookPrefs(t *testing.T) {
	for _, c := range []struct {
		key  string
		in   any
		want any
	}{
		{"themePreset", "Clay", "clay"}, {"themePreset", "plum", nil}, {"themePreset", "x\"><script>", nil}, {"themePreset", []any{"clay"}, nil},
		{"contrast", "high", "high"}, {"contrast", "max", nil}, {"density", "Compact", "compact"}, {"density", "tight", nil},
		{"accentColor", "#A1B2C3", "#a1b2c3"}, {"accentColor", "", ""}, {"accentColor", "#fff", nil}, {"accentColor", "red", nil},
		{"accentColor", "#a1b2c3;background:url(//x)", nil}, {"accentColor", "#a1b2c3\n", nil}, {"accentColor", int64(123456), nil}, {"accentColor", nil, nil},
	} {
		got, _ := SanitizeUIPrefs(yamlrt.Map{{Key: c.key, Value: c.in}}).Get(c.key)
		if got != c.want {
			t.Errorf("%s %q: %v, want %v", c.key, c.in, got, c.want)
		}
	}
}

func TestThePageKnowsEveryPreset(t *testing.T) {
	src, err := os.ReadFile("../../static/js/look.js")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^        '?([a-z-]+)'?: \{ name:`).FindAllSubmatch(src, -1) {
		names = append(names, string(m[1]))
	}
	if !slices.Equal(names, ThemePresets) {
		t.Errorf("look.js has %v, the server takes %v", names, ThemePresets)
	}
}

func TestNavPrefs(t *testing.T) {
	list := func(names ...any) []any { return names }
	for _, c := range []struct {
		key  string
		in   any
		want string
	}{
		{"navOrder", list("logs", "live", "logs", "nope", "<b>", int64(3)), "[logs live]"}, {"navOrder", "logs", ""},
		{"navPinned", list("services", "dashboard"), "[services dashboard]"}, {"navPinned", list(), "[]"},
		{"navHidden", list("middlewares", "services", "live", "dashboard"), "[middlewares live]"},
		{"startTab", "logs", "logs"}, {"startTab", "", ""}, {"startTab", "nope", ""}, {"navFoldProviders", true, "true"},
		{"dashColumns", int64(3), "3"}, {"dashColumns", "9", ""}, {"dashFields", list("status", "secret", "domain"), "[status domain]"}, {"dashFields", list(), "[]"},
	} {
		got, _ := SanitizeUIPrefs(yamlrt.Map{{Key: c.key, Value: c.in}}).Get(c.key)
		text := ""
		if got != nil {
			text = fmt.Sprint(got)
		}
		if text != c.want {
			t.Errorf("%s %v: %q, want %q", c.key, c.in, text, c.want)
		}
	}
}
