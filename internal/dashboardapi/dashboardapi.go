package dashboardapi

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/sendfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	iconMaxAge  = 86400
	missingIcon = "private, max-age=300"
)

type API struct {
	Paths        *settings.Paths
	Settings     *settings.Store
	Reach        *reach.Client
	Lookup       func(string) (string, bool)
	AppDir       string
	Now          func() time.Time
	PingClock    func() float64
	AgentProblem func(c *gate.Call, id string) *gate.Reply

	once     sync.Once
	releases *dashboard.Releases
	icons    *dashboard.Icons
}

func (a *API) setup() {
	a.once.Do(func() {
		a.releases = &dashboard.Releases{Reach: a.Reach, Now: a.Now}
		a.icons = &dashboard.Icons{Dir: filepath.Join(filepath.Dir(a.Settings.Path), "cache"), Reach: a.Reach, Now: a.Now}
	})
}

func (a *API) Releases() *dashboard.Releases {
	a.setup()
	return a.releases
}

func (a *API) Handlers() map[string]gate.Handler {
	a.setup()
	return map[string]gate.Handler{
		"api_overview":          decided(a.object("/api/overview")),
		"api_version":           decided(a.object("/api/version")),
		"api_entrypoints":       decided(a.entrypoints),
		"api_ping":              decided(a.ping),
		"api_manager_version":   decided(a.managerVersion),
		"dashboard_icon":        decided(a.icon),
		"dashboard_config_get":  decided(a.configGet),
		"dashboard_config_post": decided(a.configPost),
	}
}

type decided func(c *gate.Call) (gate.Reply, bool)

func (d decided) Prepare(*gate.Call) bool         { return true }
func (d decided) Limits(*gate.Call) []*gate.Limit { return nil }
func (d decided) Serve(c *gate.Call) gate.Reply   { return c.State.(gate.Reply) }

func (d decided) Decide(c *gate.Call) bool {
	r, ok := d(c)
	c.State = r
	return ok
}

func jsonReply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

type server interface {
	Get(ctx context.Context, path string) traefikapi.Result
	GetAll(ctx context.Context, path string, complete *[]bool) traefikapi.Result
	Ping(ctx context.Context, clock func() float64) (int64, bool, error)
}

func (a *API) loaded() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func (a *API) host(c *gate.Call) (server, bool) {
	_, ok := a.loaded()
	return &traefikapi.Client{Settings: a.Settings, Reach: a.Reach, Getenv: c.Getenv, Warn: c.Warn(), Error: c.Error()}, ok
}

func (a *API) object(path string) func(c *gate.Call) (gate.Reply, bool) {
	return func(c *gate.Call) (gate.Reply, bool) {
		srv, ok := a.host(c)
		if !ok {
			return gate.Reply{}, false
		}
		res := srv.Get(c.Request().Context(), path)
		if res.None || !settings.Truthy(res.Value) {
			return jsonReply(200, map[string]any{})
		}
		return jsonReply(200, traefikapi.Plain(res.Value))
	}
}

func (a *API) entrypoints(c *gate.Call) (gate.Reply, bool) {
	srv, ok := a.host(c)
	if !ok {
		return gate.Reply{}, false
	}
	res := srv.GetAll(c.Request().Context(), "/api/entrypoints", nil)
	if res.None {
		return jsonReply(502, map[string]any{"error": c.T().Gettext("Traefik API unreachable")})
	}
	return jsonReply(200, traefikapi.Plain(res.Value))
}

func (a *API) ping(c *gate.Call) (gate.Reply, bool) {
	srv, ok := a.host(c)
	if !ok {
		return gate.Reply{}, false
	}
	clock := a.PingClock
	if clock == nil {
		clock = reach.MonotonicClock()
	}
	ms, up, err := srv.Ping(c.Request().Context(), clock)
	if err != nil {
		return gate.Reply{}, false
	}
	if !up {
		return jsonReply(503, map[string]any{"ok": false, "latency_ms": nil})
	}
	return jsonReply(200, map[string]any{"ok": true, "latency_ms": ms})
}

func (a *API) staticConfigured(c *gate.Call, s yamlrt.Map) (bool, bool) {
	paths := a.Paths
	if paths == nil {
		paths = &settings.Paths{Store: a.Settings, AppDir: a.AppDir}
	}
	path, _, ok := paths.Configured("static", s, c.Warn())
	return path != "", ok
}

func (a *API) managerVersion(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.loaded()
	if !ok {
		return gate.Reply{}, false
	}
	static, ok := a.staticConfigured(c, s)
	if !ok {
		return gate.Reply{}, false
	}
	srv, _ := a.host(c)
	var tfk dashboard.Release
	done := make(chan struct{})
	go func() {
		defer close(done)
		tfk = a.releases.Info(dashboard.TraefikRepo)
	}()
	mgr := a.releases.Info(dashboard.ManagerRepo)
	res := srv.Get(c.Request().Context(), "/api/version")
	<-done
	running := ""
	if m, isMap := res.Value.(yamlrt.Map); isMap && !res.None {
		v, _ := m.Get("Version")
		running = dashboard.StripV(v)
	}
	return jsonReply(200, map[string]any{
		"version":                  version.App,
		"repo":                     dashboard.ManagerRepo,
		"static_config_configured": static,
		"latest":                   mgr.Tag,
		"release_url":              mgr.URL,
		"release_notes":            mgr.Notes,
		"release_error":            mgr.ErrorText(c.T()),
		"traefik_latest":           tfk.Tag,
		"traefik_release_url":      tfk.URL,
		"traefik_running":          running,
	})
}

const iconPrefix = "/api/dashboard/icon/"

func (a *API) icon(c *gate.Call) (gate.Reply, bool) {
	raw, ok := strings.CutPrefix(c.Path(), iconPrefix)
	if !ok || strings.Contains(raw, "/") {
		return gate.NotFound(), true
	}
	f, ok := a.icons.Get(c.Request().Context(), dashboard.Slug(raw))
	if !ok {
		return gate.Reply{Status: 404, Ctype: "text/html; charset=utf-8", Header: http.Header{"Cache-Control": {missingIcon}}}, true
	}
	return sendfile.Answer(c.Request(), f, iconMaxAge, a.now()), true
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}
