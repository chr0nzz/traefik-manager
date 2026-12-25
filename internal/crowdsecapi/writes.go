package crowdsecapi

import (
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	unbanPrefix   = "/api/crowdsec/decisions/"
	defaultReason = "manual ban from Traefik Manager"
	notAnAddress  = "Not an IP address or a range such as 203.0.113.0/24. Nothing was sent to CrowdSec"
)

func answer(r gate.Reply) func(*gate.Call) gate.Reply {
	return func(*gate.Call) gate.Reply { return r }
}

func refuse(c *gate.Call, status int, msg string) (func(*gate.Call) gate.Reply, bool) {
	r, ok := problem(c, status, msg)
	return answer(r), ok
}

func (a *API) writable(c *gate.Call) (q *crowdsec.Query, configured, ok bool) {
	q, ok = a.query(c)
	return q, ok && q.URL != "" && (q.Key != "" || q.HasMachine()), ok
}

func field(d flaskjson.Dict, k, def string) (string, bool) {
	v, ok := d.Get(k, def).(string)
	return settings.PyStrip(v), ok
}

func alertBody(value, scope, kind, duration, reason, now string) []byte {
	item := func(kv ...any) yamlrt.Map {
		m := make(yamlrt.Map, 0, len(kv)/2)
		for i := 0; i < len(kv); i += 2 {
			m = append(m, yamlrt.Item{Key: kv[i].(string), Value: kv[i+1]})
		}
		return m
	}
	return []byte(notify.PyJSONDump([]any{item(
		"capacity", int64(0),
		"decisions", []any{item("duration", duration, "origin", "manual", "scenario", reason, "scope", scope, "type", kind, "value", value, "simulated", false)},
		"events", []any{}, "events_count", int64(1), "labels", nil, "leakspeed", "0",
		"message", reason, "scenario", reason, "scenario_hash", "", "scenario_version", "",
		"simulated", false,
		"source", item("ip", value, "scope", scope, "value", value),
		"start_at", now, "stop_at", now,
	)}))
}

func (a *API) add(c *gate.Call) (func(*gate.Call) gate.Reply, bool) {
	q, configured, ok := a.writable(c)
	if !ok {
		return nil, false
	}
	if !configured {
		return refuse(c, 503, notConfigured)
	}
	body, ok := flaskjson.Read(c)
	if !ok {
		return nil, false
	}
	v, bad := flaskjson.Strict(body)
	if bad != nil {
		return answer(*bad), true
	}
	d := flaskjson.AsDict(v)
	if !d.OK {
		return nil, c.RefuseObject()
	}
	value, ok1 := field(d, "value", "")
	kind, ok2 := field(d, "type", "ban")
	duration, ok3 := field(d, "duration", "24h")
	reason, ok4 := "", true
	if raw := d.Get("reason", ""); settings.Truthy(raw) {
		reason, ok4 = field(d, "reason", "")
	}
	for i, ok := range []bool{ok1, ok2, ok3, ok4} {
		if !ok {
			return nil, c.RefuseField([]string{"value", "type", "duration", "reason"}[i])
		}
	}
	if reason == "" {
		reason = defaultReason
	}
	switch {
	case value == "":
		return refuse(c, 400, "IP/Range is required")
	case kind != "ban" && kind != "captcha" && kind != "bypass":
		return refuse(c, 400, "Invalid type")
	}
	target, scope, known := crowdsec.BanTarget(value)
	if !known {
		return refuse(c, 400, notAnAddress)
	}
	payload := alertBody(target, scope, kind, duration, reason, c.Now().UTC().Format("2006-01-02T15:04:05Z"))
	return func(c *gate.Call) gate.Reply {
		q := a.Client.Query(c.Request().Context(), q.Config, c.Info(), c.Warn())
		if !q.Write("POST", "/v1/alerts", payload) {
			r, _ := problem(c, 502, "Failed to add decision - check LAPI permissions")
			return r
		}
		q.ResetDecisions()
		q.ResetAlerts()
		return gate.JSONReply(200, map[string]any{"ok": true})
	}, true
}

func (a *API) unban(c *gate.Call) (func(*gate.Call) gate.Reply, bool) {
	digits, found := strings.CutPrefix(c.Path(), unbanPrefix)
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		digits = "0"
	}
	id, err := strconv.ParseInt(digits, 10, 64)
	if !found || err != nil || digits[0] < '0' || digits[0] > '9' {
		return refuse(c, 400, "The decision id must be a positive whole number")
	}
	q, configured, ok := a.writable(c)
	if !ok {
		return nil, false
	}
	if !configured {
		return refuse(c, 503, notConfigured)
	}
	return func(c *gate.Call) gate.Reply {
		q := a.Client.Query(c.Request().Context(), q.Config, c.Info(), c.Warn())
		if !q.Write("DELETE", "/v1/decisions/"+digits, nil) {
			r, _ := problem(c, 500, "Failed to delete decision")
			return r
		}
		q.ResetDecisions()
		a.Notify.Add("success", notify.Translated(&i18n.Spec{ID: "Decision %(id)s deleted (IP unbanned)", Params: []i18n.Param{{Key: "id", Value: id}}}), "crowdsec", true)
		return gate.JSONReply(200, map[string]any{"ok": true})
	}, true
}
