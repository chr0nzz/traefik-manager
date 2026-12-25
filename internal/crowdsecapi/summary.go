package crowdsecapi

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"math/big"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const rowCap = 500

var alertKeys = []string{"id", "uuid", "scenario", "scenario_version", "events_count", "capacity", "leakspeed", "simulated",
	"machine_id", "message", "start_at", "stop_at", "created_at", "source", "meta"}

func counts(m map[string]int64) yamlrt.Map {
	out := make(yamlrt.Map, 0, len(m))
	for k, n := range m {
		out = append(out, yamlrt.Item{Key: k, Value: n})
	}
	return out
}

func idList(rows []any) string {
	var ids []*big.Int
	for _, d := range rows {
		if id, ok := crowdsec.Integer(crowdsec.Field(d, "id")); ok {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].Cmp(ids[j]) < 0 })
	var b strings.Builder
	for i, id := range ids {
		if i > 0 && id.Cmp(ids[i-1]) == 0 {
			continue
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(id.String())
	}
	return b.String()
}

func versionOf(decisions, alerts []any, decisionsOK, alertsOK bool) string {
	bit := map[bool]string{true: "1", false: "0"}
	if !decisionsOK {
		decisions = nil
	}
	if !alertsOK {
		alerts = nil
	}
	sum := sha1.Sum([]byte(idList(decisions) + "|" + idList(alerts) + "|" + bit[decisionsOK] + bit[alertsOK]))
	return hex.EncodeToString(sum[:])[:16]
}

func decisionBlock(active []any, stale, problem string) yamlrt.Map {
	origins, types := map[string]int64{}, map[string]int64{}
	rows := []any{}
	var own, listed, wide int64
	if problem == "" {
		for _, d := range active {
			origin := originOf(d)
			origins[origin]++
			types[lowered(crowdsec.Field(d, "type"))]++
			if subscribed(origin) {
				listed++
			} else {
				own++
				if origin != "crowdsec" {
					rows = append(rows, d)
				}
			}
			if crowdsec.Text(crowdsec.Field(d, "scope")) != "Ip" {
				wide++
			}
		}
	} else {
		active = nil
	}
	crowdsec.ByNewest(rows)
	return yamlrt.Map{
		{Key: "ok", Value: problem == ""}, {Key: "error", Value: problem}, {Key: "stale", Value: stale},
		{Key: "total", Value: int64(len(active))}, {Key: "own", Value: own}, {Key: "subscribed", Value: listed},
		{Key: "wide", Value: wide}, {Key: "origins", Value: counts(origins)}, {Key: "types", Value: counts(types)},
		{Key: "rows", Value: rows[:min(len(rows), rowCap)]}, {Key: "rows_more", Value: int64(max(0, len(rows)-rowCap))},
	}
}

func alertRows(alerts, active []any, decisionsOK bool) []any {
	handled := map[string]bool{}
	for _, d := range active {
		scope := crowdsec.Field(d, "scope")
		if v, ok := crowdsec.Field(d, "value").(string); ok && (scope == "Ip" || scope == "Range") {
			handled[v] = true
		}
	}
	out := make([]any, 0, len(alerts))
	for _, a := range alerts {
		row := yamlrt.Map{}
		m := a.(yamlrt.Map)
		for _, k := range alertKeys {
			if v, ok := m.Get(k); ok {
				row = append(row, yamlrt.Item{Key: k, Value: v})
			}
		}
		if decisionsOK {
			source := crowdsec.Field(a, "source")
			at := crowdsec.Field(source, "ip")
			if !settings.Truthy(at) {
				at = crowdsec.Field(source, "value")
			}
			v, ok := at.(string)
			row = append(row, yamlrt.Item{Key: "handled", Value: ok && handled[v]})
		}
		out = append(out, row)
	}
	crowdsec.ByNewest(out)
	return out
}

func (a *API) summary(c *gate.Call) (gate.Reply, bool) {
	vals := c.Args()
	q, ok := a.query(c)
	if !ok {
		return gate.Reply{}, false
	}
	if q.URL == "" {
		return problem(c, 503, notConfigured)
	}
	full := wantsFull(vals)
	var active []any
	stale, refused := "", ""
	if msg := bouncer(q); msg != "" {
		refused = c.T().Gettext(msg)
	} else {
		rows, old, err := q.Decisions(full)
		switch {
		case err != nil:
			refused = shown(c, err)
			if !unavailable(err) {
				c.Error().Print("CrowdSec summary decisions error")
			}
		default:
			active = rows
			if note := staleNote(old); note != nil {
				stale = i18n.Render(note, c.T())
			}
		}
	}
	alerts, _, err := q.Alerts(full)
	alertsOK := err == nil
	block := yamlrt.Map{{Key: "ok", Value: alertsOK}, {Key: "limit", Value: q.AlertLimit},
		{Key: "capped", Value: alertsOK && q.AlertLimit > 0 && int64(len(alerts)) >= q.AlertLimit}}
	if err != nil {
		status := int64(0)
		var gone *crowdsec.Unavailable
		if errors.As(err, &gone) {
			status = int64(gone.Status)
		} else {
			c.Error().Print("CrowdSec summary alerts error")
		}
		block = append(block, yamlrt.Item{Key: "error", Value: shown(c, err)}, yamlrt.Item{Key: "status", Value: status},
			yamlrt.Item{Key: "rows", Value: []any{}})
	}
	version := versionOf(active, alerts, refused == "", alertsOK)
	if want := vals.Get("version"); want == version {
		return reply(200, yamlrt.Map{{Key: "version", Value: version}, {Key: "unchanged", Value: true}})
	}
	if alertsOK {
		block = append(block, yamlrt.Item{Key: "error", Value: ""}, yamlrt.Item{Key: "status", Value: int64(200)},
			yamlrt.Item{Key: "rows", Value: alertRows(alerts, active, refused == "")})
	}
	return reply(200, yamlrt.Map{{Key: "version", Value: version}, {Key: "decisions", Value: decisionBlock(active, stale, refused)},
		{Key: "alerts", Value: block}})
}

func unavailable(err error) bool {
	var gone *crowdsec.Unavailable
	return errors.As(err, &gone)
}
