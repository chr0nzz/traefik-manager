package routesapi

import (
	"cmp"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

const (
	ownNone    = "none"
	ownOpen    = "open"
	ownKeep    = "keep"
	ownBlocked = "blocked"
)

var ownRank = map[string]int{ownNone: 0, ownOpen: 1, ownKeep: 2, ownBlocked: 3}

type ownRoute struct {
	State  string
	Hosts  []string
	Routes []string
	Names  []string
	Points []string
	Why    *i18n.Spec
	Label  string
}

func cleanHosts(names ...string) []string {
	var out []string
	for _, n := range names {
		n = readiness.CleanHost(n)
		if n == "" || net.ParseIP(strings.Trim(n, "[]")) != nil || slices.Contains(out, n) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func hostOfURL(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" {
		return ""
	}
	return u.Hostname()
}

func why(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func named1(key, value string) i18n.Param { return i18n.Param{Key: key, Value: value} }

type wayRouter struct {
	readiness.Router
	reach   readiness.Reach
	profile string
}

type wayJudge struct {
	routers []wayRouter
	inFiles map[string]bool
	state   func(profile string) string
}

func newWayJudge(live []readiness.Router, inFiles map[string]bool, state func(profile string) string) *wayJudge {
	j := &wayJudge{inFiles: inFiles, state: state}
	for _, r := range readiness.RealNames(live) {
		if r.TLS && r.Proto != "udp" {
			j.routers = append(j.routers, wayRouter{r, readiness.ReachOf(r.Rule), readiness.ProfileOf(r)})
		}
	}
	return j
}

func (r wayRouter) on(point string) bool {
	return len(r.EntryPoints) == 0 || slices.Contains(r.EntryPoints, point)
}

func (j *wayJudge) points() []string {
	var out []string
	for _, r := range j.routers {
		for _, p := range r.EntryPoints {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (j *wayJudge) isOpen(profile string) bool {
	return profile == routes.OpenProfile || profile == routes.OpenProfile+"@file"
}

func (j *wayJudge) loose(host, point string, fixed []wayRouter) *wayRouter {
	var above *wayRouter
	for i, r := range fixed {
		if r.reach.Whole && (above == nil || r.Priority > above.Priority) {
			above = &fixed[i]
		}
	}
	for i, r := range j.routers {
		if r.reach.Fixed || r.Passthrough || !r.on(point) || !r.reach.May(host) {
			continue
		}
		if r.Proto == "tcp" && len(fixed) > 0 && len(r.reach.Patterns) > 0 && slices.Equal(r.reach.Patterns, []string{".*"}) {
			continue
		}
		if r.Proto == "http" && above != nil && r.Priority > 0 && above.Priority > r.Priority {
			continue
		}
		return &j.routers[i]
	}
	return nil
}

func (j *wayJudge) judge(hosts []string) ownRoute {
	worst := ownRoute{State: ownNone}
	take := func(o ownRoute) {
		merged := worst
		if ownRank[o.State] > ownRank[worst.State] {
			merged.State, merged.Why, merged.Label = o.State, o.Why, o.Label
		}
		merged.Hosts, merged.Routes, merged.Points = union(worst.Hosts, o.Hosts), union(worst.Routes, o.Routes), union(worst.Points, o.Points)
		if merged.Names = union(worst.Names, o.Names); merged.State == ownBlocked {
			merged.Names = nil
		}
		worst = merged
	}
	type place struct{ host, point string }
	seen := map[place]bool{}
	var queue []place
	add := func(host, point string) {
		if p := (place{host, point}); !seen[p] {
			seen[p] = true
			queue = append(queue, p)
		}
	}
	for _, point := range j.points() {
		for _, host := range hosts {
			add(host, point)
		}
	}
	for start := len(queue); len(queue) > 0; start-- {
		at := queue[0]
		queue = queue[1:]
		one, more := j.at(at.host, at.point, start > 0)
		take(one)
		if one.State == ownKeep {
			for _, r := range more {
				for _, h := range r.reach.Hosts {
					for _, p := range r.EntryPoints {
						add(h, p)
					}
				}
			}
		}
	}
	return worst
}

func union(a, b []string) []string {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return out
}

func (j *wayJudge) at(host, point string, asked bool) (ownRoute, []wayRouter) {
	var fixed []wayRouter
	for _, r := range j.routers {
		if !r.on(point) || !slices.Contains(r.reach.Hosts, host) || !r.reach.Fixed {
			continue
		}
		if r.Proto == "tcp" {
			o := ownRoute{State: ownOpen, Hosts: []string{host}, Routes: []string{r.Name}, Points: []string{point}}
			if !r.Passthrough {
				o.State, o.Why = ownBlocked, why("%(name)s is a TCP route, which cannot be kept open here", named1("name", r.Name))
			}
			return o, nil
		}
		fixed = append(fixed, r)
	}
	o := ownRoute{State: ownKeep, Points: []string{point}, Hosts: []string{host}}
	block := func(w *i18n.Spec) (ownRoute, []wayRouter) {
		o.State, o.Why, o.Names = ownBlocked, w, nil
		return o, nil
	}
	loose := j.loose(host, point, fixed)
	if len(fixed) == 0 {
		if loose == nil || !asked {
			return ownRoute{State: ownNone}, nil
		}
		o.Routes = []string{loose.Name}
		return block(why("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", named1("name", loose.Name)))
	}
	profiles := map[string]bool{}
	for _, r := range fixed {
		o.Routes = append(o.Routes, r.Name)
		if name := r.profile; j.isOpen(name) {
			profiles[routes.OpenProfile] = true
		} else {
			profiles[name] = true
		}
	}
	slices.Sort(o.Routes)
	o.Routes = slices.Compact(o.Routes)
	if loose != nil {
		o.Routes = union(o.Routes, []string{loose.Name})
		return block(why("%(name)s has no fixed host name and can also answer for %(host)s. With a profile for only one of them, Traefik would refuse requests", named1("name", loose.Name), named1("host", host)))
	}
	conflict := why("Several routes on %(host)s use different TLS profiles, so Traefik uses the profile default for all of them. A profile of its own would not work", named1("host", host))
	open := profiles[routes.OpenProfile]
	delete(profiles, routes.OpenProfile)
	if open && len(profiles) > 0 && !(len(profiles) == 1 && profiles["default"]) || len(profiles) > 1 {
		return block(conflict)
	}
	for _, r := range fixed {
		if r.Conflicted && !open {
			return block(conflict)
		}
	}
	profile := routes.OpenProfile
	for p := range profiles {
		profile = p
	}
	if profile != "default" {
		if profile == routes.OpenProfile {
			profile = fixed[0].profile
		}
		switch j.state(profile) {
		case "strict", "refused":
			return block(why("%(name)s already uses the profile %(profile)s, which takes only post-quantum encryption", named1("name", o.Routes[0]), named1("profile", profile)))
		case "classic", "preferred", "default":
			o.State = ownOpen
			return o, fixed
		}
		return block(why("Traefik Manager cannot see what the TLS profile %(profile)s of %(name)s allows", named1("profile", profile), named1("name", o.Routes[0])))
	}
	for _, r := range fixed {
		if j.isOpen(r.profile) {
			continue
		}
		bare, provider, _ := strings.Cut(r.Name, "@")
		if provider != "file" {
			if provider == "docker" || provider == "swarm" {
				o.Label = "traefik.http.routers." + bare + ".tls.options=" + routes.OpenProfile + "@file"
			}
			return block(why("%(name)s does not come from a config file, so Traefik Manager cannot give it a TLS profile of its own", named1("name", r.Name)))
		}
		if !j.inFiles[bare] && len(r.EntryPoints) == 1 {
			bare = strings.TrimPrefix(bare, r.EntryPoints[0]+"-")
		}
		if !j.inFiles[bare] {
			return block(why("The route %(name)s is not in the config files Traefik Manager edits, or is there twice", named1("name", bare)))
		}
		o.Names = append(o.Names, bare)
	}
	return o, fixed
}

func (j *wayJudge) anyLoose() *wayRouter {
	i := slices.IndexFunc(j.routers, func(r wayRouter) bool {
		return !r.reach.Fixed && !r.Passthrough && (r.Conflicted || r.profile == "default")
	})
	if i < 0 {
		return nil
	}
	return &j.routers[i]
}

type ownInput struct {
	used    []string
	leading []string
}

func (j *wayJudge) find(in ownInput) (own ownRoute, also []ownRoute) {
	own = j.judge(in.used)
	for _, host := range in.leading {
		if slices.Contains(own.Hosts, host) {
			continue
		}
		if o := j.judge([]string{host}); o.State != ownNone {
			also = append(also, o)
		}
	}
	slices.SortStableFunc(also, func(a, b ownRoute) int { return cmp.Compare(ownRank[a.State], ownRank[b.State]) })
	if own.State == ownNone {
		for _, state := range []string{ownKeep, ownBlocked, ownOpen} {
			if i := slices.IndexFunc(also, func(o ownRoute) bool { return o.State == state }); i >= 0 {
				own = also[i]
				also = slices.Delete(slices.Clone(also), i, i+1)
				break
			}
		}
	}
	if own.State == ownNone && len(in.used) == 0 {
		if r := j.anyLoose(); r != nil {
			own = ownRoute{State: ownBlocked, Hosts: in.used, Routes: []string{r.Name}, Points: r.EntryPoints,
				Why: why("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", named1("name", r.Name))}
		}
	}
	return own, also
}
