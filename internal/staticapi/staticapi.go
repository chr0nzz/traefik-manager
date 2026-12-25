package staticapi

import (
	"fmt"
	"os"

	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type API struct {
	Settings *settings.Store
	Paths    *settings.Paths
	Reach    *reach.Client
	Control  *traefikctl.Control
	Limits   *traefikctl.Limits
	Notify   *notify.Store
	Routes   *routesapi.API
	Backups  *backupsapi.API
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_static_available": view(a.available),
		"api_static_status":    view(a.status),
		"api_static_restart":   restart{a},
		"api_traefik_runtime":  view(a.runtime),

		"api_static_config_get":          view(a.read),
		"api_static_config_save":         saver{a},
		"api_static_section_update":      edit{a.section},
		"api_static_trusted_ips_preview": edit{a.preview},
		"api_plugins_install":            installer{a},
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

func (a *API) settings() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func (a *API) staticPath(c *gate.Call) (string, bool) {
	s, ok := a.settings()
	if !ok {
		return "", false
	}
	path, _, ok := a.Paths.Configured("static", s, c.Warn())
	return path, ok
}

func (a *API) available(c *gate.Call) (gate.Reply, bool) {
	path, ok := a.staticPath(c)
	if !ok {
		return gate.Reply{}, false
	}
	found := false
	if path != "" {
		_, err := os.Stat(path)
		found = err == nil
	}
	return gate.JSONReply(200, map[string]any{"available": found}), true
}

func (a *API) status(c *gate.Call) (gate.Reply, bool) {
	path, ok := a.staticPath(c)
	if !ok {
		return gate.Reply{}, false
	}
	tc := &traefikapi.Client{Settings: a.Settings, Reach: a.Reach, Getenv: c.Getenv, Warn: c.Warn(), Error: c.Error()}
	res := tc.Get(c.Request().Context(), "/api/overview")
	return gate.JSONReply(200, map[string]any{
		"up":                res.Odd || !res.None && res.Value != nil,
		"configured":        path != "",
		"path":              path,
		"restart_method":    a.Control.Method(),
		"traefik_container": a.Control.Container(),
		"proxy_too_open":    a.Control.ProxyTooOpen(c.Request().Context()),
		"restart_error":     "",
	}), true
}

func (a *API) runtime(c *gate.Call) (gate.Reply, bool) {
	method, container := a.Control.Method(), a.Control.Container()
	switch {
	case a.Control.UsesDocker():
		return gate.JSONReply(200, map[string]any{"method": method, "runtime": "docker", "container": container,
			"proxy_too_open": a.Control.ProxyTooOpen(c.Request().Context())}), true
	case method == traefikctl.MethodSignal:
		if a.Control.ContainerFound(c.Request().Context()) {
			return gate.JSONReply(200, map[string]any{"method": method, "runtime": "docker", "container": container}), true
		}
		return gate.JSONReply(200, map[string]any{"method": method, "runtime": "native", "container": nil}), true
	}
	return gate.JSONReply(200, map[string]any{"method": method, "runtime": "unknown", "container": nil}), true
}

type restart struct{ a *API }

func (h restart) Prepare(c *gate.Call) bool         { return true }
func (h restart) Limits(c *gate.Call) []*gate.Limit { return nil }
func (h restart) Decide(c *gate.Call) bool          { return true }

func (h restart) Serve(c *gate.Call) gate.Reply {
	slot, wait := h.a.Limits.Take(c.Remote(), traefikctl.HostScope, traefikctl.Now(c))
	if wait > 0 {
		return traefikctl.Refusal(c, wait)
	}
	done := false
	defer func() {
		if !done {
			h.a.Limits.GiveBack(slot)
		}
	}()
	problem := h.a.Control.Restart(c.Request().Context(), c.Info(), c.Error())
	if problem != nil {
		c.Error().Print(fmt.Sprintf("Traefik restart failed for %s (RESTART_METHOD %s)", c.Remote(), settings.PyRepr(h.a.Control.Method())))
		return gate.JSONReply(500, map[string]any{"ok": false, "error": i18n.Render(problem, c.T())})
	}
	done = true
	c.Info().Printf("Traefik restarted via static config by %s", c.Remote())
	h.a.Notify.Add("warning", notify.Translated(&i18n.Spec{ID: "Traefik restarted"}), "traefik", true)
	return gate.JSONReply(200, map[string]any{"ok": true})
}
