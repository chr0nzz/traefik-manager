package viewtest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func withAccent(t *testing.T, body string) string {
	t.Helper()
	var v1 struct {
		Prefs map[string]any `json:"ui_prefs"`
	}
	if err := json.Unmarshal([]byte(body), &v1); err != nil {
		t.Fatal(err)
	}
	look := yamlrt.Map{}
	for _, k := range []string{"themePreset", "accentColor"} {
		if v, ok := v1.Prefs[k]; ok {
			look = append(look, yamlrt.Item{Key: k, Value: v})
		}
	}
	a := settings.AccentOf(look)
	return `{"accent":{"dark":"` + a.Dark + `","light":"` + a.Light + `"},` + strings.TrimPrefix(body, "{")
}
