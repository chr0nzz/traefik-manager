package dashboardapi

import (
	"errors"
	"path/filepath"

	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const ownRoute = "traefik-manager"

func ConfigPath(settingsPath string) string {
	return settings.OwnFile(settingsPath, "dashboard")
}

func (a *API) config(c *gate.Call) dashboard.Config {
	return dashboard.Config{Path: ConfigPath(a.Settings.Path), Now: a.Now, Info: c.Info(), Error: c.Error()}
}

func (a *API) configGet(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.loaded()
	if !ok {
		return gate.Reply{}, false
	}
	server, _ := c.Query("server")
	own, _ := s.Get("self_route")
	sr, _ := own.(yamlrt.Map)
	name, _ := sr.Get("router_name")
	if !settings.Truthy(name) {
		name = ownRoute
	}
	scope, err := a.config(c).Read().Scope(server)
	if err != nil {
		return a.badFile(c)
	}
	out := map[string]any{
		"custom_groups":   traefikapi.Plain(scope.Groups),
		"route_overrides": traefikapi.Plain(scope.Overrides),
		"tm_route_name":   traefikapi.Plain(name),
	}
	if len(scope.Order) > 0 {
		out["group_order"] = scope.Order
	}
	return jsonReply(200, out)
}

func (a *API) badFile(c *gate.Call) (gate.Reply, bool) {
	text := i18n.Render(&i18n.Spec{ID: "%(file)s cannot be read: %(error)s", Params: []i18n.Param{
		{Key: "file", Value: filepath.Base(ConfigPath(a.Settings.Path))}, {Key: "error", Value: "a section in it is not a map or a list"}}}, c.T())
	return jsonReply(409, map[string]any{"ok": false, "error": text, "message": text})
}

func (a *API) configPost(c *gate.Call) (gate.Reply, bool) {
	body, ok := flaskjson.Read(c)
	if !ok {
		return gate.Reply{}, false
	}
	v, refused := flaskjson.Strict(body)
	if refused != nil {
		return *refused, true
	}
	d := flaskjson.AsDict(v)
	if !d.OK {
		return gate.Reply{}, c.RefuseObject()
	}
	server, isText := d.Get("server", "").(string)
	if !isText && settings.Truthy(d.Get("server", "")) {
		return gate.Reply{}, c.RefuseField("server")
	}
	if server == "" {
		server, _ = c.Query("server")
	}
	if key := dashboard.ScopeKey(server); key != "" {
		if r := a.AgentProblem(c, key); r != nil {
			return *r, true
		}
	}
	scope, err := dashboard.Clean(d.M)
	if err != nil {
		if _, isMap := d.Get("route_overrides", nil).(yamlrt.Map); !isMap && settings.Truthy(d.Get("route_overrides", nil)) {
			return gate.Reply{}, c.RefuseField("route_overrides")
		}
		return gate.Reply{}, c.RefuseField("custom_groups")
	}
	err = a.config(c).Save(server, scope)
	var no *dashboard.RefusedError
	switch {
	case err == nil:
		return jsonReply(200, map[string]any{"ok": true})
	case errors.As(err, &no):
		msg := i18n.Render(&i18n.Spec{ID: "%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
			Params: []i18n.Param{{Key: "file", Value: filepath.Base(no.Path)}, {Key: "error", Value: no.Reason()}}}, c.T())
		c.Error().Printf("The dashboard file was not saved: %v", no.Err)
		return jsonReply(409, map[string]any{"ok": false, "error": msg, "message": msg})
	case errors.Is(err, dashboard.ErrNotAMap):
		return a.badFile(c)
	}
	c.Error().Printf("The dashboard file was not saved: %v", err)
	text := c.T().Gettext("Save failed")
	return jsonReply(500, map[string]any{"ok": false, "error": text, "message": text})
}
