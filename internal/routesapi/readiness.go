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

func (a *API) readiness(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.readableSettings()
	if !ok {
		return gate.Reply{}, false
	}
	server := settings.PyStrip(queryArg(c, "server"))
	raw, unknown, ok := a.tlsAnswer(c, server)
	if !ok {
		return gate.Reply{}, false
	}
	if unknown {
		msg := c.T().Gettext("Agent not found")
		return jsonReply(404, map[string]any{"ok": false, "error": msg, "message": msg})
	}
	var ag *agentcfg.Agent
	if server != "" {
		if ag, ok = a.agentByID(c, server); !ok || ag == nil {
			return gate.Reply{}, false
		}
	}
	files, short, ok := a.readinessFiles(c, raw)
	if !ok {
		return gate.Reply{}, false
	}
	in := readiness.Input{Now: time.Now(), Version: a.traefikVersion(c, ag), ConfigKnown: true}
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
	in.Routers, in.RoutersKnown = a.liveRoutersOf(c, ag, budget)
	if text, known := a.staticText(c, s, ag, budget); known {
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
	body, err := json.Marshal(readiness.Check(in, c.T()))
	return gate.Reply{Status: 200, Ctype: "application/json", Body: body}, err == nil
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
	if o, has := m["observability"].(map[string]any); has {
		r.Unlogged = o["accessLogs"] == false
	}
	return r
}
