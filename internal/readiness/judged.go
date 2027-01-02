package readiness

import (
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func (c *Count) judged() *Count {
	if c == nil {
		return nil
	}
	out := *c
	out.PQ, out.Classic, out.Other = max(0, c.PQ-c.Left.PQ), max(0, c.Classic-c.Left.Classic-c.Search), max(0, c.Other-c.Left.Other)
	out.Routers, out.Days, out.Curves = slices.Clone(c.Routers), slices.Clone(c.Days), slices.Clone(c.Curves)
	for i, s := range c.Routers {
		out.Routers[i].PQ, out.Routers[i].Classic = max(0, s.PQ-s.Left.PQ), max(0, s.Classic-s.Left.Classic-s.Search)
		out.Routers[i].Other, out.Routers[i].Without = max(0, s.Other-s.Left.Other), max(0, s.Without-s.Left.Without)
	}
	for i, d := range c.Days {
		out.Days[i].PQ, out.Days[i].Classic, out.Days[i].Other = max(0, d.PQ-d.Left.PQ), max(0, d.Classic-d.Left.Classic-d.Search), max(0, d.Other-d.Left.Other)
	}
	for i, x := range c.Curves {
		out.Curves[i].N = max(0, x.N-x.Left)
	}
	return &out
}

func (in Input) leftOut(past savedDays) (out []Note) {
	open, there := in.openRoutes(), map[string]bool{}
	for _, r := range in.Routers {
		there[r.Name] = true
	}
	all, bots, search := past.bots, map[string]int64{}, map[string]int64{}
	for name, r := range past.routes {
		bots[name], search[name] = r.Bots, r.Search
	}
	if c := in.Count; c != nil {
		all += c.Bots
		for _, s := range c.Routers {
			bots[s.Router], search[s.Router] = bots[s.Router]+s.Left.all(), search[s.Router]+s.Search
		}
		home := c.Home
		if c.Bots == 0 && home == 0 {
			home = c.Stray.all()
		}
		if home > 0 {
			many := "%(num)d requests matched no route, so they do not decide"
			out = append(out, Note{Code: "no_route", spec: &i18n.Spec{ID: "%(num)d request matched no route, so it does not decide", Plural: &many, N: home}})
		}
	}
	names := func(list map[string]int64) Names {
		var some []string
		for name, n := range list {
			if n > 0 && name != "" && !open[name] && (there[name] || !in.RoutersKnown) {
				some = append(some, name)
			}
		}
		return Few(some)
	}
	if on := names(bots); all > 0 && on.All > 0 {
		many := "%(num)d requests from the internet looked like scanners, so they do not decide. Look for them in the access log, on these routes: %(names)s"
		out = append(out, Note{Code: "bots", spec: &i18n.Spec{ID: "%(num)d request from the internet looked like a scanner, so it does not decide. Look for it in the access log, on this route: %(names)s", Plural: &many, N: all, Params: []i18n.Param{param("names", on.shown())}}})
	} else if all > 0 {
		many := "%(num)d requests from the internet looked like scanners, so they do not decide. Look for them in the access log"
		out = append(out, Note{Code: "bots", spec: &i18n.Spec{ID: "%(num)d request from the internet looked like a scanner, so it does not decide. Look for it in the access log", Plural: &many, N: all}})
	}
	if past.before > 0 {
		many := "An earlier version left out up to %(num)d more requests on days whose log is gone. It did not note the routes"
		out = append(out, Note{Code: "bots_before", spec: &i18n.Spec{ID: "An earlier version left out up to %(num)d more request on days whose log is gone. It did not note the route", Plural: &many, N: past.before}})
	}
	if lost := names(search); lost.All > 0 {
		out = append(out, Note{Code: "search", spec: &i18n.Spec{ID: "Search engines would no longer reach: %(names)s", Params: []i18n.Param{param("names", lost.shown())}}})
	}
	return out
}
