package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	maxRouteAnswer = 8 << 20
	maxSkippedText = 16 << 20
)

var (
	errSettings = errors.New("the settings of the routes cannot be read")
	errTraefik  = errors.New("the answer of Traefik cannot be read")
)

func (c *Checks) routesOf(ctx context.Context, a *server) (routeSource, bool) {
	var src routeSource
	var err error
	who := "the host"
	if a == nil {
		src, err = c.hostRoutes(ctx)
	} else {
		if !c.usable(ctx, a) {
			return routeSource{}, false
		}
		who = "agent " + a.name
		src, err = c.agentRoutes(ctx, a)
	}
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, errSkip) {
			c.tell(c.Error, "routes of "+who, fmt.Sprintf("Route check could not list the routes of %s: %v", who, err))
		}
		return routeSource{}, false
	}
	c.fine("routes of " + who)
	return src, true
}

func (c *Checks) links(server string) yamlrt.Map {
	scope, err := c.Dashboard.Read().Scope(server)
	if err != nil {
		c.tell(c.Error, "dashboard links "+server, "Route check could not read the dashboard links: "+notify.OneLine(err.Error()))
		return nil
	}
	c.fine("dashboard links " + server)
	return scope.Overrides
}

func routeSettings(s yamlrt.Map) (disabled, ledger *routes.Dict, self string, err error) {
	dict := func(key string) *routes.Dict {
		v, _ := s.Get(key)
		if v == nil {
			return routes.NewDict()
		}
		conv, cerr := routes.Convert(v)
		d, isDict := conv.(*routes.Dict)
		if cerr != nil || !isDict {
			err = errSettings
			return routes.NewDict()
		}
		return d
	}
	disabled, ledger = dict("disabled_routes"), dict("managed_middlewares")
	v, _ := s.Get("self_route")
	conv, cerr := routes.Convert(v)
	if cerr != nil {
		return nil, nil, "", errSettings
	}
	return disabled, ledger, routes.SelfRouteName(conv), err
}

func ownHost(s yamlrt.Map) string {
	self, _ := s.Get("self_route")
	domain, _ := get(self, "domain").(string)
	return strings.ToLower(settings.PyStrip(domain))
}

func (c *Checks) hostRoutes(ctx context.Context) (routeSource, error) {
	out := routeSource{id: HostServer, complete: true}
	s := c.cycle().settings
	disabled, ledger, _, err := routeSettings(s)
	if err != nil {
		return out, err
	}
	list, ok := c.Configs()
	if !ok {
		return out, errConfigs
	}
	budget := routes.NewBudget()
	var files []*routes.Parsed
	var skipped []skippedFile
	skip := func(path string) {
		raw, _ := fileio.ReadRegular(path, maxSkippedText)
		skipped = append(skipped, skippedFile{configpaths.Basename(path), string(raw)})
	}
	for _, path := range list.Paths {
		parsed, err := routes.ReadFileContext(ctx, budget, path)
		if err != nil || parsed.ReadError || parsed.Error != nil {
			skip(path)
		}
		if err == nil {
			files = append(files, parsed)
		}
	}
	api := c.traefikAPI(0)
	var mu sync.Mutex
	raw := map[string]any{}
	fetched := map[string]any{}
	fetch := func(path string) (any, error) {
		mu.Lock()
		conv, done := fetched[path]
		mu.Unlock()
		if done {
			return conv, nil
		}
		var parts []bool
		res := api.GetAll(ctx, path, &parts)
		mu.Lock()
		defer mu.Unlock()
		if res.None || len(parts) > 0 {
			out.complete = out.complete && !strings.HasSuffix(path, "/routers")
		}
		if !res.None {
			var err error
			if conv, err = routes.FromJSON(res.Value); err == nil {
				raw[path] = res.Value
			}
		}
		fetched[path] = conv
		return conv, nil
	}
	multi := len(list.Paths) > 1
	apps, odd, err := buildAround(files, func(files []*routes.Parsed, live bool) ([]any, error) {
		in := &routes.Input{Files: files, Multi: multi, DirSet: list.DirSet, DisabledRoutes: disabled, Ledger: ledger,
			EntryPointMW: routes.NewDict, IncludeExternal: live, IncludeInternal: live, Fetch: fetch}
		if !live {
			in.Fetch = func(string) (any, error) { return nil, nil }
		}
		built, _, err := routes.Build(in)
		if err != nil {
			return nil, err
		}
		return built.Apps, nil
	})
	if err != nil {
		return out, err
	}
	for _, path := range odd {
		skip(path)
	}
	if _, err := fetch("/api/http/services"); err != nil {
		return out, err
	}
	links, own := c.links(HostServer), ownHost(s)
	out.health = healthOf(raw["/api/http/services"])
	out.rows = rowsOf(apps, own, links)
	c.addSkipped(&out, skipped, raw["/api/http/routers"], raw["/api/http/services"], multi, own, links)
	return out, nil
}

type skippedFile struct{ name, text string }

type fileWords struct {
	name  string
	words map[string]bool
}

func wordsOf(skipped []skippedFile) []fileWords {
	out := make([]fileWords, len(skipped))
	for i, f := range skipped {
		out[i].name = f.name
		if len(skipped) < 2 {
			continue
		}
		out[i].words = map[string]bool{}
		for word := range strings.FieldsFuncSeq(f.text, func(r rune) bool { return r <= ' ' || strings.ContainsRune(`:"',{}[]`, r) }) {
			out[i].words[word] = true
		}
	}
	return out
}

func buildAround(files []*routes.Parsed, build func(files []*routes.Parsed, live bool) ([]any, error)) (apps []any, skipped []string, err error) {
	if apps, err = build(files, true); err == nil {
		return apps, nil, nil
	}
	var good []*routes.Parsed
	for _, f := range files {
		if _, err := build([]*routes.Parsed{f}, false); err != nil {
			skipped = append(skipped, f.Path)
			continue
		}
		good = append(good, f)
	}
	if apps, err = build(good, true); err == nil {
		return apps, skipped, nil
	}
	apps, err = build(good, false)
	return apps, skipped, err
}

func ownerOf(router string, files []fileWords) string {
	owner := ""
	for _, f := range files {
		if f.words != nil && !f.words[router] {
			continue
		}
		if owner != "" {
			return ""
		}
		owner = f.name
	}
	return owner
}

func (c *Checks) addSkipped(out *routeSource, skipped []skippedFile, routers, services any, multi bool, own string, links yamlrt.Map) {
	about := "skipped files of " + out.id
	if len(skipped) == 0 {
		c.fine(about)
		return
	}
	out.complete = false
	var names []string
	for _, f := range skipped {
		names = append(names, tidy(f.name, maxRouteName))
	}
	c.tell(c.Warn, about, "Route check cannot read "+strings.Join(names, ", ")+" and takes its routes from Traefik")
	have := map[string]bool{}
	for _, row := range out.rows {
		have[row.id] = true
	}
	servers := map[string][]any{}
	rows, _ := services.([]any)
	for _, svc := range rows {
		name, _ := get(svc, "name").(string)
		list, _ := get(get(svc, "loadBalancer"), "servers").([]any)
		for _, item := range list {
			if address, _ := get(item, "url").(string); address != "" {
				servers[name] = append(servers[name], address)
			}
		}
	}
	var apps []any
	files := wordsOf(skipped)
	live, _ := routers.([]any)
	for _, r := range live {
		full, _ := get(r, "name").(string)
		name, isFile := strings.CutSuffix(full, "@file")
		if !isFile || name == "" {
			continue
		}
		id := name
		if multi {
			file := ownerOf(name, files)
			if file == "" {
				continue
			}
			id = file + "::" + name
		}
		if have[id] {
			continue
		}
		have[id] = true
		service, _ := get(r, "service").(string)
		rule, _ := get(r, "rule").(string)
		app := map[string]any{"id": id, "name": name, "protocol": "http", "rule": rule, "tls": settings.Truthy(get(r, "tls")), "service_name": service}
		full = service
		if !strings.Contains(full, "@") {
			full += "@file"
		}
		if list := servers[full]; len(list) > 0 {
			app["servers"], app["target"] = list, list[0]
		}
		apps = append(apps, app)
	}
	out.rows = append(out.rows, rowsOf(apps, own, links)...)
}

func (c *Checks) agentRoutes(ctx context.Context, a *server) (routeSource, error) {
	out := routeSource{id: a.id, name: a.name, complete: true}
	disabled, ledger, self, err := routeSettings(c.cycle().settings)
	if err != nil {
		return out, err
	}
	resp, err := c.ask(ctx, a, "/api/configs", maxRouteAnswer)
	if err != nil {
		return out, err
	}
	if resp.Status != http.StatusOK {
		return out, fmt.Errorf("HTTP %d", resp.Status)
	}
	budget := routes.NewBudget()
	texts, ok := agentcfg.Texts(resp.Body, budget)
	if !ok {
		return out, errAnswer
	}
	var files []*routes.Parsed
	var skipped []skippedFile
	for _, f := range texts {
		parsed, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil || parsed.Error != nil {
			skipped = append(skipped, skippedFile{configpaths.Basename(f[0]), f[1]})
		}
		if err == nil {
			files = append(files, parsed)
		}
	}
	if ctx.Err() != nil {
		return out, errSkip
	}
	live := func(path string) (raw yamlrt.Map, ok bool, err error) {
		resp, err := c.ask(ctx, a, path, maxRouteAnswer)
		if errors.Is(err, errSkip) {
			return nil, false, err
		}
		if err != nil {
			return nil, false, nil
		}
		if resp.Status >= http.StatusBadRequest {
			return yamlrt.Map{}, true, nil
		}
		v, err := decodeAnswer(resp.Body)
		raw, isMap := v.(yamlrt.Map)
		return raw, err == nil && isMap, nil
	}
	rawRouters, ok1, err := live("/api/traefik/routers")
	if err != nil {
		return out, err
	}
	rawServices, ok2, err := live("/api/traefik/services")
	if err != nil {
		return out, err
	}
	if !ok1 || !ok2 {
		rawRouters, rawServices = yamlrt.Map{}, yamlrt.Map{}
	}
	routers, err1 := routes.FromJSON(rawRouters)
	services, err2 := routes.FromJSON(rawServices)
	if err1 != nil || err2 != nil {
		return out, errTraefik
	}
	if len(rawRouters) == 0 || get(rawRouters, "complete") == false {
		out.complete = false
	}
	hostFiles, _ := c.Configs()
	multi := len(hostFiles.Paths) > 1
	apps, odd, err := buildAround(files, func(files []*routes.Parsed, live bool) ([]any, error) {
		in := &routes.AgentList{Files: files, AgentID: a.id, Routers: routers, Services: services, Disabled: disabled, Ledger: ledger, Skip: self, Multi: multi}
		if !live {
			in.Routers, in.Services = routes.NewDict(), routes.NewDict()
		}
		built, err := routes.BuildAgentList(in)
		if err != nil {
			return nil, err
		}
		return built.Apps, nil
	})
	if err != nil {
		return out, err
	}
	for _, name := range odd {
		text := ""
		for _, f := range texts {
			if f[0] == name {
				text = f[1]
			}
		}
		skipped = append(skipped, skippedFile{configpaths.Basename(name), text})
	}
	links := c.links(a.id)
	out.health = healthOf(rawServices)
	out.rows = rowsOf(apps, "", links)
	c.addSkipped(&out, skipped, get(rawRouters, "http"), get(rawServices, "http"), multi, "", links)
	if len(out.rows) > maxAgentRoutes {
		out.rows, out.complete = out.rows[:maxAgentRoutes], false
		c.tell(c.Warn, "many routes "+a.id, fmt.Sprintf("Agent %s has more than %d routes, only the first %d are checked", a.name, maxAgentRoutes, maxAgentRoutes))
	}
	return out, nil
}
