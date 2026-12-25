package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	crowdsecEvery   = 5 * time.Minute
	crowdsecWorkers = 2
	maxAlertAnswer  = 32 << 20
	maxAlertField   = 4 << 10
	maxAlertText    = 200
	maxAlertsRead   = 5000
	hostAlerts      = "local"
)

type attack struct {
	id      int64
	hasID   bool
	created float64
	dated   bool
	row     any
}

func alertID(v any) (int64, bool) {
	if !settings.Truthy(v) {
		return 0, false
	}
	n, err := settings.PyIntCall(v)
	if err != nil {
		return 0, false
	}
	small, ok := n.(int64)
	return small, ok
}

func attackOf(alert any) attack {
	out := attack{}
	out.id, out.hasID = alertID(get(alert, "id"))
	if text, _ := get(alert, "created_at").(string); text != "" {
		if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
			out.created, out.dated = float64(at.UnixMicro())/1e6, true
		}
	}
	short := func(v any, key string) yamlrt.Item {
		return yamlrt.Item{Key: key, Value: textOf(get(v, key), maxAlertText)}
	}
	source := get(alert, "source")
	out.row = yamlrt.Map{short(alert, "scenario"), {Key: "events_count", Value: get(alert, "events_count")},
		{Key: "source", Value: yamlrt.Map{short(source, "ip"), short(source, "value"), short(source, "cn"), short(source, "as_name"), short(source, "as_number")}}}
	return out
}

func small(raw json.RawMessage) any {
	if len(raw) == 0 || len(raw) > maxAlertField {
		return nil
	}
	v, err := decodeAnswer(raw)
	if err != nil {
		return nil
	}
	return v
}

func readAttacks(body []byte) ([]attack, bool) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if tok != json.Delim('[') {
		return nil, tok == nil || tok == json.Delim('{')
	}
	var out []attack
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, false
		}
		if len(out) >= maxAlertsRead || raw[0] != '{' {
			continue
		}
		var row struct {
			ID       json.RawMessage `json:"id"`
			Created  json.RawMessage `json:"created_at"`
			Scenario json.RawMessage `json:"scenario"`
			Events   json.RawMessage `json:"events_count"`
			Source   struct {
				IP     json.RawMessage `json:"ip"`
				Value  json.RawMessage `json:"value"`
				CN     json.RawMessage `json:"cn"`
				Name   json.RawMessage `json:"as_name"`
				Number json.RawMessage `json:"as_number"`
			} `json:"source"`
		}
		var odd *json.UnmarshalTypeError
		if err := json.Unmarshal(raw, &row); err != nil && !errors.As(err, &odd) {
			return nil, false
		}
		out = append(out, attackOf(yamlrt.Map{{Key: "id", Value: small(row.ID)}, {Key: "created_at", Value: small(row.Created)},
			{Key: "scenario", Value: small(row.Scenario)}, {Key: "events_count", Value: small(row.Events)},
			{Key: "source", Value: yamlrt.Map{{Key: "ip", Value: small(row.Source.IP)}, {Key: "value", Value: small(row.Source.Value)},
				{Key: "cn", Value: small(row.Source.CN)}, {Key: "as_name", Value: small(row.Source.Name)}, {Key: "as_number", Value: small(row.Source.Number)}}}}))
	}
	_, err = dec.Token()
	return out, err == nil
}

func newAttacks(found []attack, mark int64, since float64, ran bool) (fresh []any, next int64) {
	highest := int64(0)
	for _, a := range found {
		highest = max(highest, a.id)
	}
	restarted := highest > 0 && highest < mark
	for _, a := range found {
		if a.id > mark || restarted && ran && a.dated && a.created > since {
			fresh = append(fresh, a.row)
		}
	}
	if restarted {
		return fresh, highest
	}
	return fresh, max(mark, highest)
}

func (c *Checks) checkAgentCrowdSec(ctx context.Context, s *State) ([]Alert, error) {
	draft := s.Draft("crowdsec")
	servers, known := c.servers()
	since, ran := s.LastRun()
	type answer struct {
		checked, configured, up bool
		found                   []attack
	}
	answers := each(c, ctx, servers, crowdsecWorkers, func(ctx context.Context, a *server) answer {
		if !c.usable(ctx, a) {
			return answer{}
		}
		resp, err := c.ask(ctx, a, "/api/crowdsec/alerts", maxAlertAnswer)
		switch {
		case errors.Is(err, errSkip):
			return answer{}
		case err == nil && resp.Status == http.StatusNotFound:
			return answer{checked: true}
		case err != nil || resp.Status != http.StatusOK:
			return answer{checked: true, configured: true}
		}
		found, ok := readAttacks(resp.Body)
		return answer{checked: true, configured: true, up: ok, found: found}
	})
	var out []Alert
	for i, a := range servers {
		r, key := answers[i], ServerKey(a.id, "lapi")
		if !r.checked {
			continue
		}
		if !r.configured {
			draft.Delete(key)
			continue
		}
		stored, _ := draft.Get(key)
		entry, _ := stored.(yamlrt.Map)
		before := get(entry, "up")
		entry = put(append(yamlrt.Map{}, entry...), "up", r.up)
		switch {
		case before != nil && sameFlag(before, r.up):
		case !r.up:
			out = append(out, alert("error", "crowdsec", a.name, say("CrowdSec LAPI is unreachable")))
		case before != nil:
			out = append(out, alert("success", "crowdsec", a.name, say("CrowdSec LAPI is reachable again")))
		}
		if r.up {
			mark, had := get(entry, "last_id").(int64)
			fresh, next := newAttacks(r.found, mark, since, ran)
			if entry = put(entry, "last_id", next); had && len(fresh) > 0 {
				if text := crowdsec.Summarise(fresh, nil); text != nil {
					out = append(out, alert("warning", "crowdsec", a.name, text))
				}
			}
		}
		draft.Set(key, entry)
	}
	if known {
		draft.Prune(knownServers(servers))
	}
	s.Commit(draft)
	return out, nil
}

func (c *Checks) checkCrowdSec(ctx context.Context, s *State) ([]Alert, error) {
	quiet := c.quiet("CrowdSec LAPI", c.Warn)
	q := c.LAPI.Query(ctx, crowdsec.FromSettings(c.cycle().settings, c.getenv), c.quiet("CrowdSec", c.Info), quiet)
	rows := q.LocalAlerts(crowdsec.AlertWindow)
	if len(rows) == 0 {
		return nil, nil
	}
	found := make([]attack, len(rows))
	for i, row := range rows {
		found[i] = attackOf(row)
	}
	draft := s.Draft("crowdsec")
	key := ServerKey(HostServer, hostAlerts)
	stored, _ := draft.Get(key)
	mark, had := get(stored, "last_id").(int64)
	since, ran := s.LastRun()
	fresh, next := newAttacks(found, mark, since, ran)
	if !had {
		fresh = nil
	}
	for _, a := range found {
		if (!had || !a.hasID) && (!ran || !a.dated || a.created > since) {
			fresh = append(fresh, a.row)
		}
	}
	draft.Set(key, yamlrt.Map{{Key: "last_id", Value: next}})
	s.Commit(draft)
	if len(fresh) == 0 {
		return nil, nil
	}
	text := crowdsec.Summarise(fresh, crowdsec.WindowLabel(crowdsec.AlertWindow))
	if text == nil {
		return nil, nil
	}
	return []Alert{alert("warning", "crowdsec", "", text)}, nil
}
