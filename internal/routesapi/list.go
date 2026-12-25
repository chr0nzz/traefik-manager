package routesapi

import (
	"context"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func setting(m yamlrt.Map, k string) (any, bool) {
	for _, it := range m {
		if it.Key == k {
			return it.Value, true
		}
	}
	return nil, false
}

func (a *API) staticPath(c *gate.Call, s yamlrt.Map) (string, bool) {
	paths := a.Paths
	if paths == nil {
		paths = &settings.Paths{Store: a.Settings, AppDir: a.AppDir}
	}
	path, _, ok := paths.Configured("static", s, c.Warn())
	return path, ok
}

func (a *API) listInput(c *gate.Call, s yamlrt.Map, files []*routes.Parsed, multi, dirSet, external, liveTLS bool) (*routes.Input, *routes.Dict, string, bool) {
	rows := map[string]*routes.Dict{}
	for _, key := range []string{"disabled_routes", "managed_middlewares"} {
		rows[key] = routes.NewDict()
		if v, _ := setting(s, key); v != nil {
			conv, err := routes.Convert(v)
			d, isDict := conv.(*routes.Dict)
			if err != nil || !isDict {
				return nil, nil, "", c.RefuseWith(BadRows(c, key))
			}
			rows[key] = d
		}
	}
	own, _ := setting(s, "self_route")
	selfRoute, _ := routes.Convert(own)
	path, ok := a.staticPath(c, s)
	if !ok {
		return nil, nil, "", false
	}
	epmw, err := routes.EntryPointMiddlewares(path)
	if err != nil {
		return nil, nil, "", false
	}
	tc := a.client(c)
	ctx := c.Request().Context()
	fetch := func(p string) (any, error) {
		res := tc.GetAll(ctx, p, nil)
		if res.None {
			return nil, nil
		}
		return routes.FromJSON(res.Value)
	}
	in := &routes.Input{Files: files, Multi: multi, DirSet: dirSet, DisabledRoutes: rows["disabled_routes"], Ledger: rows["managed_middlewares"],
		EntryPointMW: func() *routes.Dict { return epmw }, Fetch: fetch, IncludeExternal: external,
		IncludeInternal: external, LiveTLS: liveTLS}
	return in, routes.CollectServices(files, routes.SelfRouteName(selfRoute)), path, true
}

const EditWait = 3 * time.Second

var (
	listSlots      = make(chan struct{}, 2)
	localEditSlots = make(chan struct{}, 2)
	agentEditSlots = make(chan struct{}, 2)
	editSlotWait   = EditWait
)

func acquireSlot(ctx context.Context, slots chan struct{}) (func(), bool) {
	select {
	case slots <- struct{}{}:
		var once sync.Once
		return func() { once.Do(func() { <-slots }) }, true
	case <-ctx.Done():
		return nil, false
	}
}

func acquireListSlot(ctx context.Context) (func(), bool) { return acquireSlot(ctx, listSlots) }

func acquireEditSlot(ctx context.Context, agent bool) (func(), bool) {
	slots := localEditSlots
	if agent {
		slots = agentEditSlots
	}
	ctx, cancel := context.WithTimeout(ctx, editSlotWait)
	defer cancel()
	return acquireSlot(ctx, slots)
}

func readConfigs(ctx context.Context, paths []string, read func(context.Context, *routes.Budget, string) (*routes.Parsed, error)) ([]*routes.Parsed, bool) {
	files := make([]*routes.Parsed, 0, len(paths))
	budget := routes.NewBudget()
	for _, p := range paths {
		if ctx.Err() != nil {
			return nil, false
		}
		parsed, err := read(ctx, budget, p)
		if err != nil {
			return nil, false
		}
		files = append(files, parsed)
	}
	return files, ctx.Err() == nil
}

type Listing struct {
	Apps        []any
	Middlewares []any
	Services    *routes.Dict
	Files       []*routes.Parsed
	DirSet      bool
	Settings    yamlrt.Map
	StaticPath  string
}

func (a *API) List(c *gate.Call, external, liveTLS bool) (*Listing, bool) {
	s, ok := a.readableSettings()
	if !ok {
		return nil, false
	}
	release, ok := acquireListSlot(c.Request().Context())
	if !ok {
		return nil, false
	}
	defer release()
	list, ok := configpaths.Current(a.paths())
	if !ok {
		return nil, false
	}
	files, ok := readConfigs(c.Request().Context(), list.Paths, routes.ReadFileContext)
	if !ok {
		return nil, false
	}
	in, services, static, ok := a.listInput(c, s, files, len(list.Paths) > 1, list.DirSet, external, liveTLS)
	if !ok {
		return nil, false
	}
	out, _, err := routes.Build(in)
	if err != nil {
		return nil, false
	}
	return &Listing{Apps: out.Apps, Middlewares: out.Middlewares, Services: services, Files: files, DirSet: list.DirSet,
		Settings: s, StaticPath: static}, true
}

func (a *API) routesList(external bool) func(c *gate.Call) (gate.Reply, bool) {
	return func(c *gate.Call) (gate.Reply, bool) {
		out, ok := a.List(c, external, !external)
		if !ok {
			return gate.Reply{}, false
		}
		return jsonReply(200, map[string]any{
			"apps": routes.Plain(out.Apps), "middlewares": routes.Plain(out.Middlewares),
			"configErrors": configErrors(c, out.Files), "services": routes.Plain(out.Services),
		})
	}
}

func errorText(c *gate.Call, p *routes.Parsed) string {
	switch {
	case p.ReadError:
		return c.T().Gettext("Could not read this file")
	case p.Error != nil && *p.Error == routes.TooLarge:
		return c.T().Gettext(routes.TooLarge)
	case p.Error != nil:
		return *p.Error
	case len(p.Dropped) > 0:
		return droppedText(c, p.Dropped[0])
	}
	return ""
}

func droppedText(c *gate.Call, section string) string {
	if section == "" {
		return c.T().Gettext("The file is not a map of sections, so nothing in it is shown")
	}
	return i18n.Render(&i18n.Spec{ID: "%(section)s is not a map, so it is not shown", Params: []i18n.Param{{Key: "section", Value: section}}}, c.T())
}

func configErrors(c *gate.Call, files []*routes.Parsed) []any {
	out := []any{}
	for _, p := range files {
		if !p.Exists {
			continue
		}
		name := configpaths.Basename(p.Path)
		if p.ReadError || p.Error != nil {
			out = append(out, map[string]any{"file": name, "error": errorText(c, p)})
		}
		for _, section := range p.Dropped {
			out = append(out, map[string]any{"file": name, "error": droppedText(c, section)})
		}
	}
	return out
}
