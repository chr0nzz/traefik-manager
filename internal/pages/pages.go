package pages

import (
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const htmlType = "text/html; charset=utf-8"

type Random interface {
	TokenHex(n int) string
}

type Pages struct {
	Renderer
	Random       Random
	AssetVersion string
}

func text(s yamlrt.Map, key string) string {
	v, _ := s.Get(key)
	out, _ := v.(string)
	return out
}

type place struct {
	tag, saved, inURL          string
	basePath, scriptRoot, path string
	query                      string
}

func (p *Pages) common(cats *i18n.Catalogs, at place) Common {
	return Common{
		HTMLLang:        at.tag,
		HTMLDir:         i18n.Direction(at.tag),
		HTMLLangCode:    i18n.CodeFor(at.tag, cats.Tags()),
		HTMLLangRegion:  i18n.RegionFor(at.tag),
		I18NCatalog:     p.language(cats, at.tag).catalog,
		LanguageOptions: cats.LanguageOptions(),
		LanguageSetting: at.saved,
		URLLanguage:     at.inURL,
		AssetVersion:    p.AssetVersion,
		BasePath:        at.basePath,
		scriptRoot:      at.scriptRoot,
		path:            at.path,
		query:           at.query,
	}
}

func lookOf(s yamlrt.Map) map[string]any {
	prefs, _ := s.Get("ui_prefs")
	chosen, _ := prefs.(yamlrt.Map)
	out := map[string]any{"mode": text(s, "default_theme")}
	for _, k := range []string{"themePreset", "accentColor", "contrast"} {
		if v := text(chosen, k); v != "" {
			out[k] = v
		}
	}
	return out
}

func (p *Pages) Common(c *gate.Call, s yamlrt.Map) Common {
	out := p.common(c.Catalogs(), place{tag: c.Language(), saved: c.SavedLanguage(), inURL: c.URLLanguage(),
		basePath: c.BasePath(), scriptRoot: c.ScriptRoot(), path: c.Path(), query: c.Request().URL.RawQuery})
	out.CSRFToken = c.CSRFToken(p.Random.TokenHex)
	out.DefaultTheme = text(s, "default_theme")
	out.Look = lookOf(s)
	return out
}

func (p *Pages) Reply(c *gate.Call, page Page) gate.Reply {
	body, err := p.Render(c.Catalogs(), page)
	if err != nil {
		c.Error().Printf("The page %s could not be made: %v", c.Path(), err)
		return gate.HTMLError(http.StatusInternalServerError, "Internal Server Error", gate.InternalError)
	}
	return gate.Reply{Status: http.StatusOK, Ctype: htmlType, Body: body}
}
