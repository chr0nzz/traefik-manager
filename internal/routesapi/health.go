package routesapi

import (
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	hostServer      = "host"
	keySep          = "|"
	defaultInterval = int64(300)
)

var intervals = []int64{60, 300, 900, 1800}

var publicFields = []string{"latency_ms", "status_code", "error", "via_target", "unverified", "note", "servers", "down_servers", "self", "at"}

func get(m yamlrt.Map, k string, def any) any {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
}

func (a *API) configDir() string {
	p := a.Settings.Path
	if !filepath.IsAbs(p) {
		p = filepath.Join(a.AppDir, p)
	}
	return filepath.Dir(filepath.Clean(p))
}

func readState(path string) yamlrt.Map {
	raw, err := fileio.ReadRegular(path, fileio.MaxStateRead)
	if err != nil || !utf8.Valid(raw) {
		return yamlrt.Map{}
	}
	doc, err := ownfile.Parse(raw)
	m, isMap := doc.Value.(yamlrt.Map)
	if err != nil || !isMap || doc.Form != ownfile.JSON {
		return yamlrt.Map{}
	}
	return m
}

func isSpec(v any) bool {
	m, ok := v.(yamlrt.Map)
	if !ok {
		return false
	}
	_, isStr := get(m, "id", nil).(string)
	return isStr
}

func finite(v any) bool {
	f, isFloat := v.(float64)
	return !isFloat || !math.IsInf(f, 0) && !math.IsNaN(f)
}

func specOf(v any) *i18n.Spec {
	m := v.(yamlrt.Map)
	s := &i18n.Spec{ID: get(m, "id", "").(string)}
	s.Ctx, _ = get(m, "ctx", nil).(string)
	if plural, isText := get(m, "plural", nil).(string); isText {
		s.Plural, s.N = &plural, int64(0)
		if n, err := settings.PyIntCall(get(m, "n", nil)); err == nil {
			s.N = n
		}
	}
	params, _ := get(m, "params", nil).(yamlrt.Map)
	for _, it := range params {
		switch x := it.Value.(type) {
		case nil, string, bool, int64:
			s.Params = append(s.Params, i18n.Param{Key: it.Key, Value: x})
		case float64:
			value := any(x)
			if !finite(x) {
				value = settings.PyStr(x)
			}
			s.Params = append(s.Params, i18n.Param{Key: it.Key, Value: value})
		default:
			if isSpec(x) {
				s.Params = append(s.Params, i18n.Param{Key: it.Key, Value: specOf(x)})
			} else {
				s.Params = append(s.Params, i18n.Param{Key: it.Key, Value: settings.PyStr(x)})
			}
		}
	}
	return s
}

func public(c *gate.Call, entry yamlrt.Map) map[string]any {
	last, isMap := get(entry, "last", nil).(yamlrt.Map)
	if !isMap {
		last = yamlrt.Map{}
	}
	rawState := get(entry, "state", nil)
	state := rawState
	if !settings.Truthy(state) {
		state = "pending"
	}
	fails := any(int64(0))
	if f := get(entry, "fails", nil); settings.Truthy(f) {
		if n, err := settings.PyIntCall(f); err == nil {
			fails = n
		}
	}
	down, _ := rawState.(string)
	source := get(last, "source", nil)
	if !settings.Truthy(source) {
		source = ""
	}
	out := map[string]any{"state": traefikapi.Plain(state), "pending": settings.IntCmp(fails, 0) > 0 && down != "down",
		"source": traefikapi.Plain(source)}
	for _, field := range publicFields {
		v := get(last, field, nil)
		if v == nil || !finite(v) {
			continue
		}
		if (field == "error" || field == "note") && isSpec(v) {
			out[field] = i18n.Render(specOf(v), c.T())
			continue
		}
		out[field] = traefikapi.Plain(v)
	}
	return out
}

func healthInterval(s yamlrt.Map) int64 {
	raw := get(s, "route_check_interval", nil)
	if !settings.Truthy(raw) {
		raw = defaultInterval
	}
	n, err := settings.PyIntCall(raw)
	if err != nil {
		return defaultInterval
	}
	if v, small := n.(int64); small {
		for _, iv := range intervals {
			if v == iv {
				return v
			}
		}
	}
	return defaultInterval
}

func (a *API) routesHealth(c *gate.Call) (gate.Reply, bool) {
	agentID := settings.PyStrip(queryArg(c, "agent_id"))
	s, ok := a.readableSettings()
	if !ok {
		return gate.Reply{}, false
	}
	if agentID != "" {
		found, ok := a.findAgent(agentID)
		if !ok {
			if r := a.AgentProblem(c, agentID); r != nil {
				return *r, true
			}
			return gate.Reply{}, false
		}
		if found == nil {
			return jsonReply(404, map[string]any{"error": c.T().Gettext("Agent not found")})
		}
	}
	server := agentID
	if server == "" {
		server = hostServer
	}
	data := readState(filepath.Join(a.configDir(), "monitor.json"))
	section, _ := get(data, "routes", nil).(yamlrt.Map)
	meta, _ := get(data, "routes_meta", nil).(yamlrt.Map)
	routes := map[string]any{}
	for _, it := range section {
		key := it.Key
		keyServer, rid := hostServer, key
		if before, after, found := strings.Cut(key, keySep); found {
			keyServer, rid = before, after
		}
		entry, isMap := it.Value.(yamlrt.Map)
		if keyServer != server || !isMap {
			continue
		}
		routes[rid] = public(c, entry)
	}
	out := map[string]any{"enabled": settings.Truthy(get(s, "route_check_enabled", true)),
		"interval": healthInterval(s), "checked_at": traefikapi.Plain(get(meta, "checked_at", nil)), "routes": routes}
	if agents, _ := get(data, "agents", nil).(yamlrt.Map); agentID != "" && get(agents, agentID, nil) == "weak" {
		out["link"] = "refused"
	}
	return jsonReply(200, out)
}
