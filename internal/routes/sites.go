package routes

import (
	"path"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	SiteOpen    = "open"
	SiteDefault = "default"
	SiteStrict  = "strict"
)

type Site struct {
	ID, State, Profile, Label string
	Hosts, Routes, Names      []string
	Why                       *i18n.Spec
	CanOpen, CanClose         bool
}

func (w *WayFiles) beaten(r wayRoute, host string, point EntryPoint) bool {
	if r.reach.Plain() {
		return false
	}
	best := int64(0)
	for _, o := range w.routes {
		if _, on := o.on(point); on && o.proto == "http" && !o.down && o.reach.Whole && slices.Contains(o.reach.Hosts, host) {
			best = max(best, o.priority)
		}
	}
	return best > 0 && (r.proto == "http" && r.priority > 0 && r.priority < best || r.proto == "tcp" && !r.reach.Any && slices.Equal(r.reach.Patterns, []string{".*"}))
}

func (w *WayFiles) encrypted(r wayRoute) bool {
	return slices.ContainsFunc(w.points, func(e EntryPoint) bool { _, on := r.on(e); return on })
}

func (w *WayFiles) Sites(tm []string, before *Dict) (out []Site) {
	sites := *w
	sites.sites = true
	group := map[string]int{}
	var groups [][]wayRoute
	for _, r := range w.routes {
		if !r.live || r.through || !w.encrypted(r) {
			continue
		}
		if !r.reach.Plain() {
			out = append(out, w.loose(r))
			continue
		}
		at := -1
		for _, h := range r.reach.Hosts {
			i, known := group[h]
			switch {
			case !known || i == at:
			case at < 0:
				at = i
			default:
				groups[at] = append(groups[at], groups[i]...)
				for other, j := range group {
					if j == i {
						group[other] = at
					}
				}
				groups[i] = nil
			}
		}
		if at < 0 {
			at, groups = len(groups), append(groups, nil)
		}
		groups[at] = append(groups[at], r)
		for _, h := range r.reach.Hosts {
			group[h] = at
		}
	}
	for _, g := range groups {
		var hosts []string
		for _, r := range g {
			hosts = append(hosts, r.reach.Hosts...)
		}
		if hosts = sortedSet(hosts); len(g) > 0 && !slices.ContainsFunc(hosts, func(h string) bool { return slices.Contains(tm, h) }) {
			out = append(out, sites.site(g, hosts, before))
		}
	}
	slices.SortFunc(out, func(a, b Site) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func (w *WayFiles) loose(r wayRoute) Site {
	s := Site{ID: r.shown(), State: SiteDefault, Profile: r.options, Routes: []string{r.shown()}, Hosts: r.reach.Hosts,
		Why: saying("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", p("name", r.shown()))}
	if r.options != defaultProfile {
		if s.State = SiteStrict; w.open(r.options) == nil {
			s.State = SiteOpen
		}
	}
	return s
}

func (w *WayFiles) site(g []wayRoute, hosts []string, before *Dict) Site {
	way, profiles := w.Judge(hosts), []string{}
	s := Site{Hosts: hosts, State: SiteDefault, Why: way.Why, Label: way.Label}
	writes := true
	for _, r := range g {
		s.Routes = append(s.Routes, r.shown())
		if r.file != "" {
			s.Names = append(s.Names, r.name)
		}
		writes = writes && r.file != "" && r.block && r.proto == "http"
		for _, point := range w.points {
			if options, on := r.on(point); on {
				profiles = append(profiles, options)
			}
		}
	}
	s.Routes, s.Names, profiles = sortedSet(s.Routes), sortedSet(s.Names), sortedSet(profiles)
	s.ID, s.Profile = s.Routes[0], profiles[0]
	switch {
	case way.State == WayKeep:
		s.CanOpen = true
	case way.State == WayOpen:
		s.State = SiteOpen
		own := slices.DeleteFunc(slices.Clone(profiles), func(n string) bool { return n == OpenProfile || slices.Contains(w.made, n) })
		s.CanClose = writes && !slices.ContainsFunc(own, func(n string) bool { return !w.versionsOnly(n, before) })
		if !s.CanClose {
			s.Profile = append(own, profiles[0])[0]
			s.Why = saying("%(name)s has the TLS profile %(profile)s, which Traefik Manager does not change", p("name", s.ID), p("profile", s.Profile))
		}
	case len(profiles) == 1 && profiles[0] != defaultProfile:
		s.State = SiteStrict
	}
	return s
}

func (w *WayFiles) versionsOnly(profile string, before *Dict) bool {
	list := w.profiles[profile]
	rest := func(d *Dict) string {
		d = copyOf(d)
		for _, name := range []string{"minVersion", "maxVersion"} {
			key, _ := anyCase(d, name)
			popKey(d, key)
		}
		return dictPrint(d)
	}
	return len(list) == 1 && rest(list[0]) == rest(before)
}

func DefaultBefore(files []*Parsed, ledger yamlrt.Map, agentID string) *Dict {
	for _, f := range files {
		if d, isMap := sectionOf(f.Display, "tls", "options").M[defaultProfile].(*Dict); isMap {
			def, row := copyOf(d), pqRow(ledger, agentID)
			minimum, curves := shownText(field(def, "minVersion")), profileTexts(field(def, "curvePreferences"))
			switch {
			case strictRow(row):
				minimum, curves = rowText(row, "minVersion"), profileTexts(asPlainList(row, "curvePreferences"))
			case strictCurves(curves):
				minimum, curves = "", nil
			}
			setFields(def, minimum, curves)
			return def
		}
	}
	return NewDict()
}

func (w *WayFiles) Proven() (read []string) {
	folders := map[string]int{}
	for _, r := range w.routes {
		if r.file != "" && r.live && !slices.Contains(read, r.file) {
			read = append(read, r.file)
			folders[path.Dir(r.file)]++
		}
	}
	for file, names := range w.held {
		if slices.Contains(read, file) {
			continue
		}
		used := slices.ContainsFunc(w.routes, func(r wayRoute) bool {
			return r.live && !r.down && r.options != defaultProfile && slices.Contains(names, r.options)
		})
		if used || folders[path.Dir(file)] > 1 {
			read = append(read, file)
		}
	}
	slices.Sort(read)
	return read
}
