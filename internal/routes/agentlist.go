package routes

import (
	"slices"
	"strings"
)

type AgentList struct {
	Files    []*Parsed
	AgentID  string
	Multi    bool
	Disabled *Dict
	Ledger   *Dict
	Broken   bool
	Routers  any
	Services any
	Skip     string
}

type AgentListed struct {
	Apps        []any
	Middlewares []any
	Services    *Dict
}

func liveMap(v any) map[string]any {
	d, _ := v.(*Dict)
	out := map[string]any{"http": []any{}, "tcp": []any{}, "udp": []any{}}
	if d != nil {
		for k, x := range d.M {
			out[k] = x
		}
	}
	return out
}

func BuildAgentList(in *AgentList) (out *AgentListed, err error) {
	defer guard(&err, nil)
	prefix := "agent_" + in.AgentID + "::"
	input := &Input{Files: in.Files, AgentID: in.AgentID, Ledger: in.Ledger, LedgerBroken: in.Broken}
	files := make([]loaded, 0, len(in.Files))
	configs := NewDict()
	for _, f := range in.Files {
		one := loaded{cf: f.Path, cfg: f.Display, p: f}
		if configs.Has(f.Path) {
			files[slices.Index(configs.Keys, f.Path)] = one
		} else {
			files = append(files, one)
		}
		configs.Set(f.Path, f.Display)
	}
	combined := map[string]*Dict{"http": NewDict(), "tcp": NewDict(), "udp": NewDict()}
	for _, l := range files {
		for _, proto := range []string{"http", "tcp", "udp"} {
			svcs := sectionServices(l.cfg, proto)
			for _, k := range svcs.Keys {
				combined[proto].SetDefault(k, svcs.M[k])
			}
		}
	}
	allRouters := liveMap(in.Routers)
	urls := serviceURLMap(liveMap(in.Services))
	b := &builder{in: input, multi: in.Multi, ledger: in.Ledger, broken: in.Broken}
	var apps []map[string]any
	middlewares := []any{}
	for _, l := range files {
		apps = append(apps, b.buildApps(l.cfg, l.cf, combined, urls, in.AgentID)...)
		middlewares = append(middlewares, buildMiddlewares(input, l)...)
	}
	apps = append(apps, externalRoutes(allRouters, urls, false)...)
	applyLiveRules(apps, allRouters)
	applyLiveTLS(apps, allRouters)
	for _, key := range in.Disabled.Keys {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if row := b.disabledApp(key[len(prefix):], in.Disabled.M[key], configs, combined); row != nil {
			apps = append(apps, row)
		}
	}
	b.headerPresets(apps, files, prefix)
	out = &AgentListed{Apps: make([]any, len(apps)), Middlewares: middlewares, Services: CollectServices(in.Files, in.Skip)}
	for i, a := range apps {
		out.Apps[i] = sendableRow(a)
	}
	return out, nil
}
