package monitor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/geoip"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/providers"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	traefikEvery = time.Minute
	geoipEvery   = 24 * time.Hour
	storageEvery = 5 * time.Minute
	updatesEvery = 24 * time.Hour
	maxTold      = 500
)

type Checks struct {
	Settings  *settings.Store
	Agents    *agentstore.Store
	Reach     *reach.Client
	Getenv    func(string) string
	Storage   *Storage
	Configs   func() (configpaths.List, bool)
	GeoIP     *geoip.Updater
	Notify    *notify.Store
	Releases  *dashboard.Releases
	LAPI      *crowdsec.Client
	Dashboard dashboard.Config
	Tabs      *providers.Tabs
	Now       func() time.Time
	Info      *log.Logger
	Warn      *log.Logger
	Error     *log.Logger

	mu      sync.Mutex
	now     *cycle
	told    map[string]string
	probe   func() ([]Problem, error)
	sources func(ctx context.Context, a *server) (routeSource, bool)
	prober  prober
}

type cycle struct {
	settings yamlrt.Map
	once     sync.Once
	servers  []*server
	known    bool
}

func (c *Checks) List() []Check {
	return []Check{
		{Name: "agents", Every: agentsEvery, Run: c.checkAgents},
		{Name: "certs", Every: certsEvery, Run: c.checkCerts},
		{Name: "traefik", Every: traefikEvery, Run: c.checkTraefik},
		{Name: "crowdsec_agents", Every: crowdsecEvery, Run: c.checkAgentCrowdSec},
		{Name: "geoip", Every: geoipEvery, Run: c.checkGeoIP},
		{Name: "storage", Every: storageEvery, Run: c.checkStorage},
		{Name: "agent_events", Every: eventsEvery, Run: c.checkAgentEvents},
		{Name: "crowdsec", Every: crowdsecEvery, Run: c.checkCrowdSec},
		{Name: "updates", Every: updatesEvery, Run: c.checkUpdates},
		{Name: "notify-flush", Every: notify.FlushInterval, Run: c.flushQueue},
		{Name: "routes", Every: routesEvery, Run: c.checkRoutes},
	}
}

func (c *Checks) Ready() bool {
	s, unreadable := c.Settings.LoadState()
	if s == nil || unreadable != "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = &cycle{settings: s}
	return true
}

func (c *Checks) cycle() *cycle {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Checks) clock() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checks) unix() float64 { return float64(c.clock().UnixMicro()) / 1e6 }

func (c *Checks) getenv(k string) string {
	if c.Getenv == nil {
		return ""
	}
	return c.Getenv(k)
}

func (c *Checks) tell(to *log.Logger, about, text string) {
	c.mu.Lock()
	if c.told == nil || len(c.told) >= maxTold {
		c.told = map[string]string{}
	}
	same := c.told[about] == text
	c.told[about] = text
	c.mu.Unlock()
	if !same && to != nil {
		to.Print(notify.OneLine(text))
	}
}

func (c *Checks) fine(about string) {
	c.mu.Lock()
	delete(c.told, about)
	c.mu.Unlock()
}

type teller struct {
	c     *Checks
	about string
	to    *log.Logger
}

func (t teller) Write(p []byte) (int, error) {
	t.c.tell(t.to, t.about, strings.TrimSpace(string(p)))
	return len(p), nil
}

func (c *Checks) quiet(about string, to *log.Logger) *log.Logger {
	if to == nil {
		return log.New(io.Discard, "", 0)
	}
	return log.New(teller{c, about, to}, "", 0)
}

func (c *Checks) traefikAPI(most int64) *traefikapi.Client {
	return &traefikapi.Client{Settings: c.Settings, Reach: c.Reach, Getenv: c.getenv, Alone: true, MaxBody: most,
		Warn: c.quiet("Traefik API", c.Warn), Error: c.quiet("Traefik API address", c.Error)}
}

func stopped(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

func get(m any, k string) any {
	x, _ := m.(yamlrt.Map)
	v, _ := x.Get(k)
	return v
}

func hidden(r rune) bool {
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == 0x200e || r == 0x200f || r == 0xfeff
}

func tidy(text string, most int) string {
	n := 0
	text = strings.Map(func(r rune) rune {
		if n >= most || hidden(r) {
			return -1
		}
		n++
		return r
	}, notify.OneLine(settings.PyStrip(text)))
	return settings.PyStrip(text)
}

func textOf(v any, most int) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return tidy(x, most)
	case yamlrt.Map, []any:
		return ""
	}
	if !settings.Truthy(v) {
		return ""
	}
	return tidy(settings.PyStr(v), most)
}

func sameFlag(v any, flag bool) bool {
	n, ok := number(v)
	return ok && (n == 1 && flag || n == 0 && !flag)
}

func say(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func p(key string, v any) i18n.Param { return i18n.Param{Key: key, Value: v} }

func alert(kind, category, server string, text *i18n.Spec) Alert {
	if server != "" {
		text = say("%(server)s: %(message)s", p("server", server), p("message", text))
	}
	return Alert{Type: kind, Message: notify.Translated(text), Category: category}
}

func (c *Checks) checkTraefik(ctx context.Context, s *State) ([]Alert, error) {
	draft := s.Draft("traefik")
	draft.MigrateHostKeys()
	var out []Alert
	settle := func(id, name string, up bool, turned []string) {
		for _, tab := range turned {
			out = append(out, alert("info", "config", name, say("%(provider)s routers found, the %(provider)s tab is now shown", p("provider", providers.Label(tab)))))
		}
		key := ServerKey(id, "up")
		before, _ := draft.Get(key)
		draft.Set(key, up)
		switch {
		case before != nil && sameFlag(before, up):
		case !up:
			out = append(out, alert("error", "traefik", name, say("Traefik API is unreachable")))
		case before != nil:
			out = append(out, alert("success", "traefik", name, say("Traefik API is reachable again")))
		}
	}
	tabs := func(about string, turned []string, err error) []string {
		if err != nil {
			c.tell(c.Error, about, fmt.Sprintf("Could not enable provider tabs for %s: %v", about, err))
			return nil
		}
		return turned
	}
	res := c.traefikAPI(maxOverview).Get(ctx, "/api/overview")
	if ctx.Err() == nil {
		up := res.Odd || !res.None && res.Value != nil
		var turned []string
		if up && !res.Odd {
			on, terr := c.Tabs.Host(res.Value)
			turned = tabs("the host", on, terr)
		}
		settle(HostServer, "", up, turned)
	}
	servers, known := c.servers()
	type answer struct {
		checked bool
		value   any
	}
	answers := each(c, ctx, servers, agentWorkers, func(ctx context.Context, a *server) answer {
		if !c.usable(ctx, a) {
			return answer{}
		}
		v, err := c.agentJSON(ctx, a, "/api/traefik/overview", maxOverview)
		return answer{checked: !errors.Is(err, errSkip), value: v}
	})
	for i, a := range servers {
		if !answers[i].checked {
			continue
		}
		var turned []string
		if answers[i].value != nil {
			on, terr := c.Tabs.Agent(a.id, answers[i].value)
			turned = tabs("agent "+a.name, on, terr)
		}
		settle(a.id, a.name, answers[i].value != nil, turned)
	}
	if known {
		c.Tabs.Keep(agentIDs(servers))
		draft.Prune(knownServers(servers))
	}
	s.Commit(draft)
	return out, nil
}

func (c *Checks) flushQueue(ctx context.Context, _ *State) ([]Alert, error) {
	c.Notify.FlushQueue(ctx, "", false)
	return nil, nil
}
