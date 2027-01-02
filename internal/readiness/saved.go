package readiness

import (
	"maps"
	"slices"
	"time"
)

type Saved struct {
	Days    map[string]map[string]SavedRoute
	Left    map[string]int64
	Before  map[string]int64
	Filling bool
	Old     bool
}

const mostSaved = 1 << 40

type SavedRoute struct{ PQ, Classic, Other, Bots, Search int64 }

func (s SavedRoute) all() int64 { return s.PQ + s.Classic + s.Other }

func number(n int64) int64 { return min(max(0, n), mostSaved) }

func (s SavedRoute) sane() SavedRoute {
	return SavedRoute{number(s.PQ), number(s.Classic), number(s.Other), number(s.Bots), number(s.Search)}
}

func (s SavedRoute) plus(o SavedRoute) SavedRoute {
	return SavedRoute{s.PQ + o.PQ, s.Classic + o.Classic, s.Other + o.Other, s.Bots + o.Bots, s.Search + o.Search}
}

func (s SavedRoute) over(o SavedRoute) SavedRoute {
	return SavedRoute{max(0, s.PQ-o.PQ), max(0, s.Classic-o.Classic), max(0, s.Other-o.Other), max(0, s.Bots-o.Bots), max(0, s.Search-o.Search)}
}

type savedDays struct {
	routes map[string]SavedRoute
	last   map[string]string
	days   map[string]int64
	beside bool
	bots   int64
	before int64
}

func (in Input) saved() (out savedDays) {
	out = savedDays{map[string]SavedRoute{}, map[string]string{}, map[string]int64{}, false, 0, 0}
	if in.Saved == nil {
		return out
	}
	live, same := map[string]bool{}, map[string]SavedRoute{}
	if in.Count != nil {
		for _, d := range in.Count.Days {
			live[d.Day] = true
		}
	}
	sameBots := int64(0)
	for day, n := range in.Saved.Left {
		if live[day] {
			sameBots += number(n)
		} else {
			out.bots += number(n)
		}
	}
	if in.Count != nil {
		sameBots = max(0, sameBots-in.Count.Bots)
	}
	for _, n := range in.Saved.Before {
		out.before += number(n)
	}
	out.bots += sameBots
	today, oldest, blank := in.Now.UTC().Format(time.DateOnly), in.Now.UTC().AddDate(0, 0, -LongestAgo).Format(time.DateOnly), false
	for _, day := range slices.Sorted(maps.Keys(in.Saved.Days)) {
		var sum SavedRoute
		for _, r := range in.Saved.Days[day] {
			sum = sum.plus(r.sane())
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil || day > today || day < oldest || sum.all()+sum.Bots+sum.Search == 0 {
			continue
		}
		if sum.all() > 0 && sum.PQ+sum.Classic == 0 {
			blank = true
			continue
		}
		total := int64(0)
		for name, r := range in.Saved.Days[day] {
			if r = r.sane(); blank {
				r.Other = 0
			}
			total += r.all()
			if r.Classic > 0 {
				out.last[name] = day
			}
			if live[day] {
				same[name] = same[name].plus(r)
			} else {
				out.routes[name] = out.routes[name].plus(r)
			}
		}
		if blank = false; total > 0 {
			out.days[day], out.beside = total, out.beside || !live[day]
		}
	}
	seen := map[string]SavedRoute{}
	if in.Count != nil {
		for _, s := range in.Count.Routers {
			seen[s.Router] = seen[s.Router].plus(SavedRoute{s.PQ, s.Classic, s.Other + s.Without, s.Left.all(), s.Search})
		}
	}
	for name, r := range same {
		out.routes[name] = out.routes[name].plus(r.over(seen[name]))
	}
	return out
}

func (d savedDays) routers(live []Seen) []Seen {
	out, done := slices.Clone(live), map[string]bool{}
	for i, s := range out {
		if more := d.routes[s.Router]; s.Router != "" && !done[s.Router] {
			done[s.Router] = true
			out[i].PQ, out[i].Classic, out[i].Other = s.PQ+more.PQ, s.Classic+more.Classic, s.Other+more.Other
			if s.LastClassic == "" && more.Classic > 0 {
				out[i].LastClassic = d.last[s.Router]
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(d.routes)) {
		if more := d.routes[name]; !done[name] && more.all() > 0 {
			row := Seen{Router: name, PQ: more.PQ, Classic: more.Classic, Other: more.Other}
			if more.Classic > 0 {
				row.LastClassic = d.last[name]
			}
			out = append(out, row)
		}
	}
	return out
}

func (d savedDays) other() (n int64) {
	for _, r := range d.routes {
		n += r.Other
	}
	return n
}
