package pages

import (
	"os"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheSignInPageHasTheLookButNoOtherSetting(t *testing.T) {
	prefs := yamlrt.Map{{Key: "themePreset", Value: "clay"}, {Key: "accentColor", Value: "#112233"}, {Key: "routeViewMode", Value: "list"}}
	look := lookOf(yamlrt.Map{{Key: "default_theme", Value: "light"}, {Key: "ui_prefs", Value: prefs}})
	if len(look) != 3 || look["mode"] != "light" || look["themePreset"] != "clay" || look["accentColor"] != "#112233" {
		t.Errorf("%v", look)
	}
	if look := lookOf(yamlrt.Map{{Key: "default_theme", Value: "dark"}}); len(look) != 1 {
		t.Errorf("%v", look)
	}
}

func TestTheLookIsThereBeforeThePageIsDrawn(t *testing.T) {
	for _, name := range []string{"index.html", "login.html"} {
		b, err := os.ReadFile("templates/" + name)
		if err != nil {
			t.Fatal(err)
		}
		page := string(b)
		script, use, end := strings.Index(page, "static/js/look.js"), strings.Index(page, "TMLook.apply("), strings.Index(page, "</head>")
		if script < 0 || use < script || end < use {
			t.Errorf("%s: script at %d, used at %d, head ends at %d", name, script, use, end)
		}
		if strings.Contains(page, "tm-theme'") {
			t.Errorf("%s: the browser's own copy counts again", name)
		}
	}
}
