package readiness

import (
	"maps"
	"slices"
	"time"
)

type Saved struct {
	Days    map[string]map[string]SavedRoute
	Filling bool
	Old     bool
}

const mostSaved = 1 << 40

type SavedRoute struct{ PQ, Classic, Other int64 }

func (s SavedRoute) all() int64 { return s.PQ + s.Classic + s.Other }

func (s SavedRoute) sane() SavedRoute {
	number := func(n int64) int64 { return min(max(0, n), mostSaved) }
	return SavedRoute{number(s.PQ), number(s.Classic), number(s.Other)}
}

func (s SavedRoute) plus(o SavedRoute) SavedRoute {
	return SavedRoute{s.PQ + o.PQ, s.Classic + o.Classic, s.Other + o.Other}
}

func (s SavedRoute) over(o SavedRoute) SavedRoute {
	return SavedRoute{max(0, s.PQ-o.PQ), max(0, s.Classic-o.Classic), max(0, s.Other-o.Other)}
}

type savedDays struct {
	routes map[string]SavedRoute
	last   map[string]string
	days   map[string]int64
	beside bool
}

func (in Input) saved() (out savedDays) {
	out = savedDays{map[string]SavedRoute{}, map[string]string{}, map[string]int64{}, false}
	if in.Saved == nil {
		return out
	}
	live, same := map[string]bool{}, map[string]SavedRoute{}
	if in.Count != nil {
		for _, d := range in.Count.Days {
			live[d.Day] = true
		}
	}
	today, oldest, blank := in.Now.UTC().Format(time.DateOnly), in.Now.UTC().AddDate(0, 0, -LongestAgo).Format(time.DateOnly), false
	for _, day := range slices.Sorted(maps.Keys(in.Saved.Days)) {
		var sum SavedRoute
		for _, r := range in.Saved.Days[day] {
			sum = sum.plus(r.sane())
		}
		if _, err := time.Parse(time.DateOnly, day); err != nil || day > today || day < oldest || sum.all() == 0 {
			continue
		}
		if sum.PQ+sum.Classic == 0 {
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
		blank, out.days[day], out.beside = false, total, out.beside || !live[day]
	}
	seen := map[string]SavedRoute{}
	if in.Count != nil {
		for _, s := range in.Count.Routers {
			seen[s.Router] = seen[s.Router].plus(SavedRoute{s.PQ, s.Classic, s.Other + s.Without})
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
