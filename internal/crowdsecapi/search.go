package crowdsecapi

import (
	"net/url"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	perDefault = 20
	perMax     = 200
)

func lowered(v any) string { return pyurl.PyLower(settings.PyStrip(crowdsec.Text(v))) }

func originOf(d any) string { return lowered(crowdsec.Field(d, "origin")) }

func subscribed(origin string) bool { return origin == "capi" || origin == "lists" }

func byHand(origin string) bool { return origin == "cscli" || origin == "manual" }

type filters struct {
	q, origin, kind, ip, scenario string
}

func readFilters(vals url.Values) filters {
	arg := func(k string) string { return settings.PyStrip(vals.Get(k)) }
	return filters{q: pyurl.PyLower(arg("q")), origin: arg("origin"), kind: pyurl.PyLower(arg("type")), ip: arg("ip"), scenario: arg("scenario")}
}

func (f filters) originOK(origin string) bool {
	switch f.origin {
	case "":
		return true
	case "subscribed":
		return subscribed(origin)
	case "own":
		return !subscribed(origin)
	case "byhand":
		return byHand(origin)
	}
	return origin == pyurl.PyLower(f.origin)
}

func (f filters) match(d any) (origin, kind, rest, text bool) {
	key := originOf(d)
	field := func(k string) any { return crowdsec.Field(d, k) }
	origin = f.originOK(key)
	kind = f.kind == "" || lowered(field("type")) == f.kind
	rest = (f.ip == "" || field("value") == f.ip) && (f.scenario == "" || field("scenario") == f.scenario)
	text = f.q == "" || strings.Contains(pyurl.PyLower(strings.Join([]string{crowdsec.Text(field("value")), crowdsec.Text(field("scenario")),
		key, crowdsec.Text(field("scope")), crowdsec.Text(field("type"))}, " ")), f.q)
	return origin, kind, rest, text
}

func pageNumber(vals url.Values, name string, fallback, most int64) int64 {
	if !vals.Has(name) {
		return fallback
	}
	n, err := settings.PyIntCall(vals.Get(name))
	switch {
	case err != nil:
		return fallback
	case settings.IntCmp(n, 1) < 0:
		return 1
	case settings.IntCmp(n, most) > 0:
		return most
	}
	return n.(int64)
}

func (a *API) search(c *gate.Call) (gate.Reply, bool) {
	vals := c.Args()
	q, ok := a.query(c)
	if !ok {
		return gate.Reply{}, false
	}
	if msg := bouncer(q); msg != "" {
		return problem(c, 503, msg)
	}
	all, stale, err := q.Decisions(false)
	if err != nil {
		return failed(c, err, "CrowdSec decisions search error")
	}
	f := readFilters(vals)
	var rows []any
	var byOrigin, byKind int64
	for _, d := range all {
		origin, kind, rest, text := f.match(d)
		if origin && kind && rest && text {
			rows = append(rows, d)
		}
		if origin && text {
			byOrigin++
		}
		if kind && text {
			byKind++
		}
	}
	crowdsec.ByNewest(rows)
	sort.SliceStable(rows, func(i, j int) bool { return !subscribed(originOf(rows[i])) && subscribed(originOf(rows[j])) })
	total := int64(len(rows))
	per := pageNumber(vals, "per", perDefault, perMax)
	pages := max(1, (total+per-1)/per)
	page := pageNumber(vals, "page", 1, pages)
	start := min((page-1)*per, total)
	r, ok := reply(200, yamlrt.Map{
		{Key: "rows", Value: append([]any{}, rows[start:min(start+per, total)]...)},
		{Key: "total", Value: total}, {Key: "page", Value: page}, {Key: "pages", Value: pages}, {Key: "per", Value: per},
		{Key: "facet_totals", Value: yamlrt.Map{{Key: "origin", Value: byOrigin}, {Key: "type", Value: byKind}}},
	})
	markStale(&r, staleNote(stale))
	return r, ok
}
