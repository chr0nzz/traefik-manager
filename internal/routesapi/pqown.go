package routesapi

import (
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

const (
	ownNone    = "none"
	ownKeep    = "keep"
	ownOpen    = "open"
	ownBlocked = "blocked"
)

type ownRoute struct {
	State  string
	Hosts  []string
	Routes []string
	Names  []string
	Why    *i18n.Spec
	Label  string
}

var (
	regexpCall = regexp.MustCompile("HostRegexp\\([`\"]([^`\"]+)[`\"]\\)")
	sniCall    = regexp.MustCompile("HostSNI\\(([^)]*)\\)")
	sniName    = regexp.MustCompile("[`\"]([^`\"]+)[`\"]")
)

func cleanHosts(names ...string) []string {
	var out []string
	for _, n := range names {
		n = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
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

func meets(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool { return slices.Contains(b, x) })
}

func ruleHosts(r readiness.Router) []string {
	if r.Proto != "tcp" {
		return cleanHosts(readiness.HostsOf(r.Rule)...)
	}
	var out []string
	for _, call := range sniCall.FindAllStringSubmatch(r.Rule, -1) {
		for _, n := range sniName.FindAllStringSubmatch(call[1], -1) {
			out = append(out, n[1])
		}
	}
	return cleanHosts(out...)
}

func matchesPattern(rule string, hosts []string) bool {
	for _, m := range regexpCall.FindAllStringSubmatch(rule, -1) {
		re, err := regexp.Compile("(?i)" + m[1])
		if err == nil && slices.ContainsFunc(hosts, re.MatchString) {
			return true
		}
	}
	return false
}

func why(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func findOwn(live []readiness.Router, hosts []string, inFiles map[string]bool, strict func(profile string) bool) ownRoute {
	own := ownRoute{State: ownNone}
	if len(hosts) == 0 {
		return own
	}
	var pool, chosen []readiness.Router
	for _, r := range readiness.RealNames(live) {
		switch {
		case !r.TLS || r.Proto == "udp":
		case r.Proto == "tcp":
			if meets(ruleHosts(r), hosts) {
				own.Hosts, own.Routes = ruleHosts(r), []string{r.Name}
				if own.State = ownOpen; !r.Passthrough {
					own.State, own.Why = ownBlocked, why("%(name)s is a TCP route, which cannot be kept open here", i18n.Param{Key: "name", Value: r.Name})
				}
				return own
			}
		default:
			pool = append(pool, r)
		}
	}
	for _, r := range pool {
		if len(ruleHosts(r)) == 0 && (matchesPattern(r.Rule, hosts)) {
			own.State, own.Routes, own.Hosts = ownBlocked, []string{r.Name}, hosts
			own.Why = why("The rule of %(name)s has no fixed host name, so Traefik cannot give it a TLS profile of its own", i18n.Param{Key: "name", Value: r.Name})
		}
	}
	known, points := slices.Clone(hosts), []string{}
	for grown := true; grown; {
		grown = false
		for i, r := range pool {
			names := ruleHosts(r)
			if r.Name == "" || !meets(names, known) || len(points) > 0 && !meets(r.EntryPoints, points) {
				continue
			}
			chosen, pool[i].Name, grown = append(chosen, r), "", true
			known, points = append(known, names...), append(points, r.EntryPoints...)
		}
	}
	if len(chosen) == 0 {
		return own
	}
	own = ownRoute{State: ownKeep}
	profiles := map[string]bool{}
	for _, r := range chosen {
		own.Hosts = append(own.Hosts, ruleHosts(r)...)
		own.Routes = append(own.Routes, r.Name)
		profiles[readiness.ProfileOf(r)] = true
		if r.Conflicted {
			own.State = ownBlocked
		}
	}
	slices.Sort(own.Hosts)
	slices.Sort(own.Routes)
	own.Hosts, own.Routes = slices.Compact(own.Hosts), slices.Compact(own.Routes)
	if own.State == ownBlocked || len(profiles) > 1 {
		own.State = ownBlocked
		own.Why = why("Several routes on %(host)s use different TLS profiles, so Traefik uses the profile default for all of them. A profile of its own would not work", i18n.Param{Key: "host", Value: strings.Join(own.Hosts, ", ")})
		return own
	}
	if profile := readiness.ProfileOf(chosen[0]); profile != "default" {
		if own.State = ownOpen; strict(profile) {
			own.State = ownBlocked
			own.Why = why("%(name)s already uses the profile %(profile)s, which takes only post-quantum encryption", i18n.Param{Key: "name", Value: own.Routes[0]}, i18n.Param{Key: "profile", Value: profile})
		}
		return own
	}
	for _, r := range chosen {
		bare, provider, _ := strings.Cut(r.Name, "@")
		if provider != "file" {
			own.State, own.Names = ownBlocked, nil
			own.Why = why("%(name)s does not come from a config file, so Traefik Manager cannot give it a TLS profile of its own", i18n.Param{Key: "name", Value: r.Name})
			if provider == "docker" || provider == "swarm" {
				own.Label = "traefik.http.routers." + bare + ".tls.options=" + routes.OpenProfile + "@file"
			}
			return own
		}
		if !inFiles[bare] && len(r.EntryPoints) == 1 {
			bare = strings.TrimPrefix(bare, r.EntryPoints[0]+"-")
		}
		if !inFiles[bare] {
			own.State, own.Names = ownBlocked, nil
			own.Why = why("The route %(name)s is not in the config files Traefik Manager edits, or is there twice", i18n.Param{Key: "name", Value: bare})
			return own
		}
		if !slices.Contains(own.Names, bare) {
			own.Names = append(own.Names, bare)
		}
	}
	return own
}
