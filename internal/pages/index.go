package pages

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type API struct {
	*Pages
	Routes *routesapi.API
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{"index": index{a}, "static_manifest": manifest{a}}
}

type index struct{ a *API }

func (index) Prepare(*gate.Call) bool         { return true }
func (index) Limits(*gate.Call) []*gate.Limit { return nil }

type indexState struct {
	page     Index
	settings yamlrt.Map
}

func (h index) Decide(c *gate.Call) bool {
	list, ok := h.a.Routes.List(c, false, false)
	if !ok {
		return false
	}
	c.State = indexState{indexPage(c, list), list.Settings}
	return true
}

func (h index) Serve(c *gate.Call) gate.Reply {
	state := c.State.(indexState)
	state.page.Common = h.a.Common(c, state.settings)
	state.page.Flashes = c.TakeFlashes()
	return h.a.Reply(c, state.page)
}

func indexPage(c *gate.Call, list *routesapi.Listing) Index {
	s := list.Settings
	lapi := crowdsec.FromSettings(s, c.Getenv)
	page := Index{
		Apps:            routes.Plain(list.Apps).([]any),
		Middlewares:     make([]Middleware, 0, len(list.Middlewares)),
		Domains:         []string{},
		CertResolvers:   []string{},
		ConfigFiles:     make([]ConfigFile, 0, len(list.Files)),
		MultiConfig:     len(list.Files) > 1,
		ConfigDirSet:    list.DirSet,
		AuthEnabled:     c.AuthRequired(),
		CrowdSecEnabled: lapi.URL != "" && (lapi.Key != "" || lapi.HasMachine()),
	}
	ack, _ := s.Get("auth_external_ack")
	page.NoAuth = !page.AuthEnabled && !settings.Truthy(ack)
	for _, f := range list.Files {
		page.ConfigFiles = append(page.ConfigFiles, ConfigFile{Label: configpaths.Basename(f.Path), Path: f.Path})
	}
	for _, m := range list.Middlewares {
		page.Middlewares = append(page.Middlewares, middleware(m))
	}
	domains, _ := s.Get("domains")
	names, _ := domains.([]any)
	for _, d := range names {
		page.Domains = append(page.Domains, settings.PyStr(d))
	}
	for _, name := range strings.Split(text(s, "cert_resolver"), ",") {
		if name = settings.PyStrip(name); name != "" {
			page.CertResolvers = append(page.CertResolvers, name)
		}
	}
	static, _ := routes.CertResolvers(list.StaticPath)
	for _, name := range static {
		if !slices.Contains(page.CertResolvers, name) {
			page.CertResolvers = append(page.CertResolvers, name)
		}
	}
	steps, _ := s.Get("log_line_steps")
	stepList, _ := steps.([]any)
	for _, v := range stepList {
		if n, isNumber := v.(int64); isNumber {
			page.LogLineSteps = append(page.LogLineSteps, n)
		}
	}
	prefs, _ := s.Get("ui_prefs")
	conv, _ := routes.Convert(prefs)
	if page.UIPrefs, _ = routes.Plain(conv).(map[string]any); page.UIPrefs == nil {
		page.UIPrefs = map[string]any{}
	}
	return page
}

func middleware(v any) Middleware {
	row, _ := v.(map[string]any)
	text := func(key string) string {
		s, _ := row[key].(string)
		return s
	}
	return Middleware{ConfigFile: text("configFile"), Name: text("name"), Type: text("type"), YAML: text("yaml")}
}
