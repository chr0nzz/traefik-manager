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

var ownOrder = []string{routes.WayKeep, routes.WayBlocked, routes.WayOpen}

func findOwn(way *routes.WayFiles, used, leading []string) (own routes.Way, also []routes.Way) {
	own = way.Judge(used)
	for _, host := range leading {
		if slices.Contains(own.Hosts, host) {
			continue
		}
		if o := way.Judge([]string{host}); o.State != routes.WayNone {
			also = append(also, o)
		}
	}
	slices.SortStableFunc(also, func(a, b routes.Way) int {
		return cmp.Compare(slices.Index(ownOrder, a.State), slices.Index(ownOrder, b.State))
	})
	if own.State == routes.WayNone && len(also) > 0 {
		return also[0], also[1:]
	}
	if own.State == routes.WayNone && len(used) == 0 {
		if loose, found := way.Loose(); found {
			return loose, nil
		}
	}
	return own, also
}
