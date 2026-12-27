package settings

import (
	"os"
	"regexp"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheAccentsAreThoseOfThePage(t *testing.T) {
	src, err := os.ReadFile("../../static/js/look.js")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?m)^        '?([a-z-]+)'?: \{ name: [^\n]*\n\s*dark: p\([^\n]*'(#[0-9a-f]{6})'\),\n\s*light: p\([^\n]*'(#[0-9a-f]{6})'\)`)
	found := row.FindAllSubmatch(src, -1)
	if len(found) != len(ThemePresets) || len(presetAccents) != len(ThemePresets) {
		t.Fatalf("%d presets in look.js, %d accents, %d names", len(found), len(presetAccents), len(ThemePresets))
	}
	for _, m := range found {
		want := Accent{Dark: string(m[2]), Light: string(m[3])}
		if got := AccentOf(yamlrt.Map{{Key: "themePreset", Value: string(m[1])}}); got != want {
			t.Errorf("%s: %v, look.js has %v", m[1], got, want)
		}
	}
}

func TestTheAccentOfTheSettings(t *testing.T) {
	first := presetAccents["default"]
	for _, c := range []struct {
		prefs any
		want  Accent
	}{
		{nil, first},
		{"text", first},
		{yamlrt.Map{}, first},
		{yamlrt.Map{{Key: "themePreset", Value: "gone"}}, first},
		{yamlrt.Map{{Key: "themePreset", Value: "clay"}, {Key: "accentColor", Value: ""}}, presetAccents["clay"]},
		{yamlrt.Map{{Key: "themePreset", Value: "clay"}, {Key: "accentColor", Value: "#A1B2C3"}}, Accent{Dark: "#a1b2c3", Light: "#a1b2c3"}},
		{yamlrt.Map{{Key: "themePreset", Value: "clay"}, {Key: "accentColor", Value: "red;url(//x)"}}, presetAccents["clay"]},
		{yamlrt.Map{{Key: "accentColor", Value: int64(123456)}}, first},
	} {
		if got := AccentOf(c.prefs); got != c.want {
			t.Errorf("%v: %v, want %v", c.prefs, got, c.want)
		}
	}
}
