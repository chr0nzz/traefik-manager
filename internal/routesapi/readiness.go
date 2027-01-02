package routesapi

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
)

const liveRouters = "/api/traefik/routers"

type readinessData struct {
	in    readiness.Input
	ag    *agentcfg.Agent
	files []*routes.Parsed
}

func (a *API) readiness(c *gate.Call) (gate.Reply, bool) {
	d, no, ok := a.readinessData(c, settings.PyStrip(queryArg(c, "server")))
	if !ok || no != nil {
		return orReply(no), ok
	}
	body, err := json.Marshal(readiness.Check(d.in, c.T()))
	return gate.Reply{Status: 200, Ctype: "application/json", Body: body}, err == nil
}

func orReply(r *gate.Reply) gate.Reply {
	if r == nil {
		return gate.Reply{}
	}
	return *r
}

func (a *API) readinessData(c *gate.Call, server string) (d *readinessData, no *gate.Reply, ok bool) {
	s, ok := a.readableSettings()
	if !ok {
		return nil, nil, false
	}
	raw, unknown, ok := a.tlsAnswer(c, server)
	if !ok {
		return nil, nil, false
	}
	if unknown {
		msg := c.T().Gettext("Agent not found")
		r, ok := jsonReply(404, map[string]any{"ok": false, "error": msg, "message": msg})
		return nil, &r, ok
	}
	d = &readinessData{}
	if server != "" {
		if d.ag, ok = a.agentByID(c, server); !ok || d.ag == nil {
			return nil, nil, false
		}
	}
	files, short, ok := a.readinessFiles(c, raw)
	if !ok {
		return nil, nil, false
	}
	d.files = files
	in := readiness.Input{Now: time.Now(), Version: a.traefikVersion(c, d.ag), ConfigKnown: true}
	if a.Now != nil {
		in.Now = a.Now()
	}
	for _, f := range files {
		in.ConfigKnown = in.ConfigKnown && !f.Unusable()
	}
	for _, row := range routes.TLSOptionsList(files, short) {
		in.Profiles = append(in.Profiles, profileOf(row))
	}
	budget := routes.NewBudget()
	in.Routers, in.RoutersKnown = a.liveRoutersOf(c, d.ag, budget)
	if text, known := a.staticText(c, s, d.ag, budget); known {
		notes, read := routes.StaticNotesOf(text)
		in.StaticKnown = read && strings.TrimSpace(text) != ""
		in.Filtered, in.Internals = notes.Filtered, notes.Internals
		for kind, st := range map[string]*routes.StaticTransport{"http": notes.HTTP, "tcp": notes.TCP} {
			if st != nil {
				in.Backends = append(in.Backends, readiness.Backend{Kind: kind, MinVersion: st.MinVersion, Curves: st.Curves})
			}
		}
	}
	for _, t := range routes.Transports(files) {
		in.Backends = append(in.Backends, readiness.Backend{Name: t.Name, Kind: t.Kind, File: t.File, MinVersion: t.MinVersion, Curves: t.Curves})
	}
	if a.PqCount != nil {
		if body := a.PqCount(c, server); body != nil {
			count := &readiness.Count{}
			if json.Unmarshal(body, count) == nil {
				in.Count = count
			}
		}
	}
	in.Saved = a.savedDays(server)
	d.in = in
	return d, nil, true
}

func (a *API) readinessFiles(c *gate.Call, raw []byte) (files []*routes.Parsed, short func(string) string, ok bool) {
	release, ok := acquireListSlot(c.Request().Context())
	if !ok {
		return nil, nil, false
	}
	defer release()
	return a.tlsSources(c, raw)
}

func profileOf(row any) readiness.Profile {
	m, _ := row.(map[string]any)
	word := func(k string) string { s, _ := m[k].(string); return s }
	p := readiness.Profile{Name: word("name"), File: word("configFile"), MinVersion: word("minVersion")}
	list, _ := m["curvePreferences"].([]any)
	for _, c := range list {
		if s, isText := c.(string); isText {
			p.Curves = append(p.Curves, s)
		}
	}
	kind := word("clientAuthType")
	p.ClientCerts = kind != "" && kind != "NoClientCert"
	return p
}

func (a *API) liveRoutersOf(c *gate.Call, ag *agentcfg.Agent, budget *routes.Budget) (out []readiness.Router, known bool) {
	var all map[string]any
	if ag != nil {
		body, _ := a.agentAnswer(c, ag, liveRouters, budget)
		if body == nil {
			return nil, false
		}
		all, _ = traefikapi.Plain(body).(map[string]any)
	} else {
		all, _ = a.protoPayload(c, "routers")
	}
	if all == nil || all["reachable"] == false {
		return nil, false
	}
	for _, proto := range []string{"http", "tcp"} {
		list, _ := all[proto].([]any)
		for _, item := range list {
			if m, isMap := item.(map[string]any); isMap {
				out = append(out, routerOf(proto, m))
			}
		}
	}
	return out, true
}

func routerOf(proto string, m map[string]any) readiness.Router {
	word := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	r := readiness.Router{Name: word(m, "name"), Rule: word(m, "rule"), Proto: proto, Provider: word(m, "provider"), Service: word(m, "service")}
	points, _ := m["entryPoints"].([]any)
	for _, p := range points {
		if s, isText := p.(string); isText {
			r.EntryPoints = append(r.EntryPoints, s)
		}
	}
	if tls, has := m["tls"].(map[string]any); has {
		r.TLS, r.Options = true, word(tls, "options")
		r.Passthrough = tls["passthrough"] == true
	}
	r.Down = m["status"] == "disabled"
	switch n := m["priority"].(type) {
	case int64:
		r.Priority = n
	case float64:
		r.Priority = int64(n)
	}
	if list, _ := m["error"].([]any); len(list) > 0 {
		r.Problem, _ = list[0].(string)
	}
	if o, has := m["observability"].(map[string]any); has {
		r.Unlogged = o["accessLogs"] == false
	}
	return r
}

func (a *API) savedDays(server string) *readiness.Saved {
	if a.Days == nil {
		return nil
	}
	d, known := a.Days.Of(server)
	out := &readiness.Saved{Days: map[string]map[string]readiness.SavedRoute{}, Left: d.Left, Before: map[string]int64{}, Filling: !known || !a.Days.Whole(server), Old: a.Days.Old(server)}
	for day, n := range d.Bots {
		out.Before[day] = max(0, n-d.Left[day])
	}
	for day, rows := range d.Days {
		out.Days[day] = map[string]readiness.SavedRoute{}
		for name, r := range rows {
			if r != nil {
				out.Days[day][name] = readiness.SavedRoute{PQ: r.PQ, Classic: r.Classic, Other: r.Other, Bots: r.Bots, Search: r.Search}
			}
		}
	}
	return out
}
