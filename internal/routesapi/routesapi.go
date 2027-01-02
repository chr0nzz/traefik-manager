package routesapi

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type API struct {
	Paths     *settings.Paths
	Settings  *settings.Store
	Reach     *reach.Client
	Lookup    func(string) (string, bool)
	AppDir    string
	Notify    *notify.Store
	Now       func() time.Time
	PingClock func() float64
	Agents    *agentstore.Store
	Pushed    func(agentID, action string)
	PqCount   func(c *gate.Call, server string) []byte
	LogLines  func(c *gate.Call, n int64) ([]string, bool)
	Days      *pqlog.Store
	Names     func(ctx context.Context, host string) ([]string, error)
	marks     wayMarks
	storeOnce sync.Once
	scans     configpaths.ScanCache
}

func (a *API) Handlers() map[string]gate.Handler {
	handlers := map[string]gate.Handler{
		"api_configs":              decided{decide: a.configs},
		"api_manager_router_names": decided{decide: a.routerNamesAny},
		"api_routes_health":        decided{decide: a.routesHealth},
		"api_routers":              decided{decide: a.routers},
		"api_router_detail":        decided{decide: a.routerDetail},
		"api_routes":               decided{decide: a.routesList(false)},
		"api_routes_all":           decided{decide: a.routesList(true)},
		"api_route_raw_get":        rawHandler{decide: a.rawGet},
		"api_route_raw_save":       rawHandler{decide: a.rawSave, notify: a.Notify, kept: a.NoteKept},
		"api_toggle_route":         editHandler{decide: a.toggle, a: a},
		"delete_entry":             editHandler{decide: a.deleteRoute, a: a},
		"save_entry":               saveHandler{a: a},
		"api_pq_readiness":         decided{decide: a.readiness},
		"api_way":                  decided{decide: answerWay},
		"api_pq_only_get":          editHandler{decide: a.pqShow, a: a},
		"api_pq_only_save":         entityHandler{editHandler{decide: a.pqSave, a: a}, "Post-quantum only save error", "The TLS profile could not be saved. See the server log for details.", ""},
		"api_traefik_curves":       decided{decide: a.traefikCurves},
		"save_middleware":          entityHandler{editHandler{decide: a.saveMiddleware, a: a}, "Middleware save error", "Error saving middleware", ""},
		"delete_middleware":        entityHandler{editHandler{decide: a.deleteMiddleware, a: a}, "Middleware delete error", "Error deleting middleware", ""},
		"api_services":             servicesView{a},
		"api_service_save":         entityHandler{editHandler{decide: a.saveService, a: a}, "Service save error", "The service could not be saved. See the server log for details.", "error"},
		"api_service_delete":       entityHandler{editHandler{decide: a.deleteService, a: a}, "Service delete error", "The service could not be deleted. See the server log for details.", "error"},
		"api_service_ownership":    entityHandler{editHandler{decide: a.ownService, a: a}, "Service ownership error", "The service could not be saved. See the server log for details.", "error"},
		"api_tls_options_list":     decided{decide: a.tlsOptions},
		"api_tls_options_save":     entityHandler{editHandler{decide: a.saveTLSOption, a: a}, "TLS profile save error", "The TLS profile could not be saved. See the server log for details.", ""},
		"api_tls_options_delete":   entityHandler{editHandler{decide: a.deleteTLSOption, a: a}, "TLS profile delete error", "The TLS profile could not be deleted. See the server log for details.", ""},
		"api_get_self_route":       decided{decide: a.selfRouteGet},
		"api_save_self_route":      selfRouteHandler{a: a},
		"api_route_ping":           decided{decide: a.ping},
	}
	for name, failed := range plainFormTexts {
		handlers[name] = plainForm{Handler: handlers[name], failed: failed}
	}
	return handlers
}

type decided struct {
	prepare func(c *gate.Call) bool
	decide  func(c *gate.Call) (gate.Reply, bool)
}

func (d decided) Prepare(c *gate.Call) bool {
	if d.prepare != nil {
		return d.prepare(c)
	}
	return true
}

func (d decided) Limits(c *gate.Call) []*gate.Limit { return nil }

func (d decided) Decide(c *gate.Call) bool {
	r, ok := d.decide(c)
	if !ok {
		return false
	}
	c.State = r
	return true
}

func (d decided) Serve(c *gate.Call) gate.Reply { return c.State.(gate.Reply) }

func jsonReply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func queryArg(c *gate.Call, name string) string {
	v, _ := c.Query(name)
	return v
}

func (a *API) paths() configpaths.Env {
	return configpaths.Env{Lookup: a.Lookup, AppDir: a.AppDir, Cache: &a.scans}
}

func (a *API) pathsNow() configpaths.Env {
	env := a.paths()
	env.Fresh = true
	return env
}

func (a *API) configs(c *gate.Call) (gate.Reply, bool) {
	list, ok := configpaths.Current(a.paths())
	if !ok {
		return gate.Reply{}, false
	}
	files := make([]any, 0, len(list.Paths))
	for _, p := range list.Paths {
		files = append(files, map[string]any{"label": configpaths.Basename(p), "path": p})
	}
	return jsonReply(200, map[string]any{"files": files, "configDirSet": list.DirSet})
}

func (a *API) client(c *gate.Call) *traefikapi.Client {
	return &traefikapi.Client{Settings: a.Settings, Reach: a.Reach, Getenv: c.Getenv, Warn: c.Warn(), Error: c.Error()}
}

func (a *API) settingsReadable() bool {
	_, ok := a.readableSettings()
	return ok
}

func (a *API) readableSettings() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	if s == nil || unreadable != "" {
		return nil, false
	}
	return s, true
}

func (a *API) routers(c *gate.Call) (gate.Reply, bool) {
	if !a.settingsReadable() {
		return gate.Reply{}, false
	}
	out, ok := a.protoPayload(c, "routers")
	if !ok {
		return gate.Reply{}, false
	}
	return jsonReply(200, out)
}

const detailPrefix = "/api/traefik/router/"

func (a *API) routerDetail(c *gate.Call) (gate.Reply, bool) {
	path := c.Path()
	if !strings.HasPrefix(path, detailPrefix) {
		return gate.Reply{}, false
	}
	protocol, name, found := strings.Cut(path[len(detailPrefix):], "/")
	if !found || protocol == "" || name == "" {
		return gate.NotFound(), true
	}
	proto := "http"
	if p := strings.ToLower(protocol); p == "tcp" || p == "udp" {
		proto = p
	}
	if name == "." || name == ".." {
		return jsonReply(400, map[string]any{"ok": false, "error": c.T().Gettext("Invalid router name")})
	}
	if !a.settingsReadable() {
		return gate.Reply{}, false
	}
	res := a.client(c).Get(c.Request().Context(), "/api/"+proto+"/routers/"+pyurl.Quote(name))
	if res.None || !settings.Truthy(res.Value) {
		return jsonReply(200, map[string]any{})
	}
	return jsonReply(200, traefikapi.Plain(res.Value))
}
