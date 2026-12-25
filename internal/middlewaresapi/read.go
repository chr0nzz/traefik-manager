package middlewaresapi

import (
	"os"
	"path/filepath"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) loaded() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func (a *API) middlewares(c *gate.Call) (gate.Reply, bool) {
	if _, ok := a.loaded(); !ok {
		return gate.Reply{}, false
	}
	srv := &traefikapi.Client{Settings: a.Settings, Reach: a.Reach, Getenv: c.Getenv, Warn: c.Warn(), Error: c.Error()}
	out := map[string]any{}
	down := 0
	for _, proto := range []string{"http", "tcp"} {
		res := srv.GetAll(c.Request().Context(), "/api/"+proto+"/middlewares", nil)
		if res.None {
			down++
		}
		out[proto] = []any{}
		if !res.None && settings.Truthy(res.Value) {
			out[proto] = traefikapi.Plain(res.Value)
		}
	}
	if down == 2 {
		return refusal(c, 502, c.T().Gettext("Traefik API unreachable"))
	}
	return jsonReply(200, out)
}

func (a *API) plugins(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.loaded()
	if !ok {
		return gate.Reply{}, false
	}
	path, _, ok := a.Paths.Configured("static", s, c.Warn())
	if !ok {
		return gate.Reply{}, false
	}
	if _, err := os.Stat(path); path == "" || err != nil {
		return jsonReply(200, map[string]any{"plugins": []any{}, "error": i18n.Render(&i18n.Spec{
			ID:     "Static config not found at %(static_path)s. Set STATIC_CONFIG_PATH env var or configure the path in Settings.",
			Params: []i18n.Param{{Key: "static_path", Value: path}}}, c.T())})
	}
	list, problem := routes.StaticPlugins(path)
	if problem != "" {
		return jsonReply(200, map[string]any{"plugins": list, "error": i18n.Render(&i18n.Spec{ID: "%(file)s cannot be read: %(error)s",
			Params: []i18n.Param{{Key: "file", Value: filepath.Base(path)}, {Key: "error", Value: problem}}}, c.T())})
	}
	return jsonReply(200, map[string]any{"plugins": list})
}

func (a *API) pluginCatalog(c *gate.Call) (gate.Reply, bool) {
	return jsonReply(200, map[string]any{"plugins": a.catalog.Versions()})
}
