package routesapi

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

type Files struct {
	Paths  []string
	Parsed []*routes.Parsed
	dirSet bool
}

func (f *Files) Readable() bool {
	for _, p := range f.Parsed {
		if p.Exists && (p.ReadError || p.Error != nil || len(p.Dropped) > 0) {
			return false
		}
	}
	return true
}

func (f *Files) ErrorsOf(c *gate.Call, section string) []any {
	out := []any{}
	for _, p := range f.Parsed {
		if p.Exists && (p.ReadError || p.Error != nil || slices.Contains(p.Dropped, "") || slices.Contains(p.Dropped, section)) {
			out = append(out, configErrors(c, []*routes.Parsed{p})...)
		}
	}
	return out
}

func (a *API) ConfigFiles(c *gate.Call) (*Files, func(), bool) {
	release, ok := acquireListSlot(c.Request().Context())
	if !ok {
		return nil, nil, false
	}
	list, ok := configpaths.Current(a.paths())
	if ok {
		var parsed []*routes.Parsed
		if parsed, ok = readConfigs(c.Request().Context(), list.Paths, routes.ReadFileContext); ok {
			return &Files{Paths: list.Paths, Parsed: parsed, dirSet: list.DirSet}, release, true
		}
	}
	release()
	return nil, nil, false
}

func (a *API) AllApps(c *gate.Call, f *Files) (apps []any, complete bool, ok bool) {
	s, ok := a.readableSettings()
	if !ok {
		return nil, false, false
	}
	in, _, _, ok := a.listInput(c, s, f.Parsed, len(f.Paths) > 1, f.dirSet, true, false)
	if !ok {
		return nil, false, false
	}
	tc := a.client(c)
	ctx := c.Request().Context()
	var mu sync.Mutex
	complete = true
	in.Fetch = func(p string) (any, error) {
		var parts []bool
		res := tc.GetAll(ctx, p, &parts)
		if strings.HasSuffix(p, "/routers") && (res.None || len(parts) > 0) {
			mu.Lock()
			complete = false
			mu.Unlock()
		}
		if res.None {
			return nil, nil
		}
		return routes.FromJSON(res.Value)
	}
	out, _, err := routes.Build(in)
	if err != nil {
		return nil, false, false
	}
	return out.Apps, complete, true
}

type Agent struct {
	rec *agentcfg.Agent
	to  *reach.Client
}

func (a *API) Agent(c *gate.Call, id string) (*Agent, bool) {
	rec, ok := a.agentByID(c, id)
	if !ok || rec == nil || a.Reach == nil {
		return nil, ok && rec == nil
	}
	return &Agent{rec: rec, to: a.Reach}, true
}

func (ag *Agent) Send(ctx context.Context, method, path string, body []byte) (*reach.Response, error) {
	return ag.to.Send(ctx, ag.rec.Request(method, path, body))
}

func (ag *Agent) FailureText(err error, t *i18n.Translations) string {
	return reach.FailureText(err, ag.rec.URL, t)
}

func (a *API) ConfigEnv() configpaths.Env { return a.paths() }
