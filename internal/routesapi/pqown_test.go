package routesapi

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func route(name, rule, options string, points ...string) readiness.Router {
	if len(points) == 0 {
		points = []string{"websecure"}
	}
	return readiness.Router{Name: name, Rule: rule, Proto: "http", TLS: true, Options: options, EntryPoints: points}
}

func wayOf(live []readiness.Router, unread ...string) *routes.WayFiles {
	sections := map[string]map[string]any{"http": {}, "tcp": {}}
	for _, r := range live {
		if name, is := strings.CutSuffix(strings.TrimPrefix(r.Name, "websecure-"), "@file"); is && r.TLS && !slices.Contains(unread, name) && !strings.HasPrefix(name, "conflicted-") {
			tls := map[string]any{"passthrough": r.Passthrough}
			if r.Options != "" {
				tls["options"] = r.Options
			}
			sections[r.Proto][name] = map[string]any{"rule": r.Rule, "entryPoints": r.EntryPoints, "service": "s", "tls": tls}
		}
	}
	profiles := map[string]any{"tm-compatible": map[string]any{"minVersion": "VersionTLS12"}, "open": map[string]any{"sniStrict": true}, "hard": map[string]any{"curvePreferences": []string{"X25519MLKEM768"}}}
	text, _ := json.Marshal(map[string]any{"http": map[string]any{"routers": sections["http"]}, "tcp": map[string]any{"routers": sections["tcp"]}, "tls": map[string]any{"options": profiles}})
	way := routes.NewWay(routes.WayTexts(context.Background(), [][2]string{{"/c/a.yml", string(text)}}), routes.WayLive{Routers: live}, nil)
	way.Choose(nil, nil, "")
	return way
}

func TestJudgingTheWay(t *testing.T) {
	down := func(r readiness.Router) readiness.Router { r.Down = true; return r }
	tcp := func(rule string, through bool, points ...string) readiness.Router {
		r := route("t@file", rule, "", points...)
		r.Proto, r.Passthrough = "tcp", through
		return r
	}
	tm, kept := route("tm@file", "Host(`tm.test`)", ""), route("tm@file", "Host(`tm.test`)", "tm-compatible@file")
	for name, tc := range map[string]struct {
		hosts       string
		routers     []readiness.Router
		state, keep string
	}{
		"plain":                           {"", []readiness.Router{tm}, "keep", "tm"},
		"other case and a dot":            {"TM.test.", []readiness.Router{route("tm@file", "Host(`Tm.Test`)", "default")}, "keep", "tm"},
		"by address, all routes have one": {"192.168.1.5", []readiness.Router{tm}, "none", ""},
		"by address, one route has none":  {"192.168.1.5", []readiness.Router{tm, route("all@file", "PathPrefix(`/`)", "")}, "blocked", ""},
		"another host only":               {"", []readiness.Router{route("a@file", "Host(`a.test`)", "")}, "none", ""},
		"PathPrefix only":                 {"", []readiness.Router{route("x@file", "PathPrefix(`/`)", "")}, "blocked", ""},
		"ClientIP only":                   {"", []readiness.Router{route("x@file", "ClientIP(`10.0.0.0/8`)", "")}, "blocked", ""},
		"Header only":                     {"", []readiness.Router{route("x@file", "Header(`a`, `b`)", "")}, "blocked", ""},
		"negated host":                    {"", []readiness.Router{route("x@file", "!Host(`a.test`)", "")}, "blocked", ""},
		"wildcard host":                   {"", []readiness.Router{route("x@file", "Host(`*.test`)", "")}, "blocked", ""},
		"pattern with a space":            {"", []readiness.Router{route("x@file", "HostRegexp( `^tm` )", "")}, "blocked", ""},
		"pattern for others":              {"", []readiness.Router{route("x@file", "HostRegexp(`^shop`)", "")}, "none", ""},
		"a pattern or everything":         {"", []readiness.Router{route("x@file", "HostRegexp(`^nope$`) || PathPrefix(`/`)", "")}, "blocked", ""},
		"a wildcard or everybody":         {"", []readiness.Router{route("x@file", "Host(`*.nope.test`) || ClientIP(`0.0.0.0/0`)", "")}, "blocked", ""},
		"an old pattern":                  {"", []readiness.Router{route("x@file", "HostRegexp(`{sub:[a-z]+}.test`)", "")}, "blocked", ""},
		"TCP for every name":              {"", []readiness.Router{tcp("HostSNI(`*`)", false)}, "blocked", ""},
		"TCP by pattern":                  {"", []readiness.Router{tcp("HostSNIRegexp(`^tm`)", false)}, "blocked", ""},
		"TCP for every name beside it":    {"", []readiness.Router{tcp("HostSNI(`*`)", false), tm}, "blocked", ""},
		"TCP for the name":                {"", []readiness.Router{tcp("HostSNI(`tm.test`)", false)}, "blocked", ""},
		"passthrough":                     {"", []readiness.Router{tcp("HostSNI(`tm.test`)", true)}, "open", ""},
		"passthrough and a route":         {"", []readiness.Router{tcp("HostSNI(`tm.test`)", true), tm}, "blocked", ""},
		"passthrough elsewhere":           {"", []readiness.Router{tcp("HostSNI(`tm.test`)", true, "a"), tm}, "keep", "tm"},
		"open profile elsewhere":          {"", []readiness.Router{route("a@file", "Host(`tm.test`)", "open@file", "a"), tm}, "keep", "tm"},
		"strict elsewhere":                {"", []readiness.Router{route("a@file", "Host(`tm.test`)", "hard@file", "a"), tm}, "blocked", ""},
		"two routes on the host":          {"", []readiness.Router{tm, route("api@file", "Host(`tm.test`) && Path(`/x`)", "")}, "keep", "api tm"},
		"a second host brings another":    {"", []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`)", "")}, "keep", "b tm"},
		"the second host has a profile":   {"", []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`)", "open@file")}, "blocked", ""},
		"kept, a second host is not":      {"", []readiness.Router{kept, route("both@file", "Host(`tm.test`) || Host(`b.test`)", "tm-compatible"), route("b@file", "Host(`b.test`)", "")}, "keep", "b"},
		"kept, a second host is Docker's": {"", []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", "tm-compatible"), route("b@docker", "Host(`b.test`)", "")}, "blocked", ""},
		"the other has a profile":         {"", []readiness.Router{tm, route("x@file", "Host(`tm.test`) && Path(`/x`)", "open@file")}, "blocked", ""},
		"the other is kept already":       {"", []readiness.Router{tm, route("x@file", "Host(`tm.test`) && Path(`/x`)", "tm-compatible@file")}, "keep", "tm"},
		"conflict already":                {"", []readiness.Router{route("websecure-conflicted-tm@file", "Host(`tm.test`)", "a@file")}, "blocked", ""},
		"kept":                            {"", []readiness.Router{kept}, "open", ""},
		"a profile of its own":            {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "open@file")}, "open", ""},
		"its own profile is strict":       {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "hard@file")}, "blocked", ""},
		"a profile nobody can read":       {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "x@kubernetescrd")}, "blocked", ""},
		"docker":                          {"", []readiness.Router{route("tm@docker", "Host(`tm.test`)", "")}, "blocked", ""},
		"docker with the label":           {"", []readiness.Router{route("tm@docker", "Host(`tm.test`)", "tm-compatible@file")}, "open", ""},
		"in a file nobody edits":          {"", []readiness.Router{route("far@file", "Host(`tm.test`)", "")}, "blocked", ""},
		"named by its entry point":        {"", []readiness.Router{route("websecure-tm@file", "Host(`tm.test`)", "")}, "keep", "tm"},
		"a pattern beside it":             {"", []readiness.Router{tm, route("all@file", "PathPrefix(`/`)", "")}, "blocked", ""},
		"kept, but a pattern beside it":   {"", []readiness.Router{kept, route("all@file", "HostRegexp(`.+`)", "")}, "blocked", ""},
		"Traefik reports an error":        {"", []readiness.Router{down(kept)}, "blocked", ""},
		"without TLS":                     {"", []readiness.Router{{Name: "tm@file", Rule: "Host(`tm.test`)", Proto: "http", EntryPoints: []string{"web"}}}, "none", ""},
	} {
		own, _ := findOwn(wayOf(tc.routers, "far"), cleanHosts(cmp.Or(tc.hosts, "tm.test")), nil)
		if own.State != tc.state || strings.Join(own.Names, " ") != tc.keep || (own.State == routes.WayBlocked) != (own.Why != nil) {
			t.Errorf("%s: %+v", name, own)
		}
	}
}

func TestOtherRoutesThatLeadHere(t *testing.T) {
	way := wayOf([]readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("two@file", "Host(`two.test`)", ""), route("three@docker", "Host(`three.test`)", "")})
	own, also := findOwn(way, []string{"tm.test"}, []string{"tm.test", "two.test", "three.test"})
	if own.State != routes.WayKeep || len(also) != 2 || also[0].Names[0] != "two" || also[1].State != routes.WayBlocked || also[1].Label != "traefik.http.routers.three.tls.options=compatible@file" {
		t.Errorf("%+v %+v", own, also)
	}
	own, also = findOwn(way, nil, []string{"three.test", "tm.test"})
	if own.State != routes.WayKeep || own.Routes[0] != "tm@file" || len(also) != 1 {
		t.Errorf("from the direct port: %+v %+v", own, also)
	}
}

func TestHandshakesTellWhatTraefikTakes(t *testing.T) {
	for name, tc := range map[string]struct {
		curves           []tls.CurveID
		classic, quantum string
	}{
		"both":    {nil, probeTook, probeTook},
		"strict":  {[]tls.CurveID{tls.X25519MLKEM768}, probeRefused, probeTook},
		"classic": {[]tls.CurveID{tls.X25519}, probeTook, probeRefused},
	} {
		srv := httptest.NewUnstartedServer(http.NotFoundHandler())
		srv.TLS = &tls.Config{CurvePreferences: tc.curves}
		srv.StartTLS()
		at := srv.Listener.Addr().String()
		if a, b := classicHandshake(context.Background(), at, "x.test"), quantumHandshake(context.Background(), at, "x.test"); a != tc.classic || b != tc.quantum {
			t.Errorf("%s: %s %s", name, a, b)
		}
		srv.Close()
		if got := classicHandshake(context.Background(), at, "x.test"); got != probeUnknown {
			t.Errorf("nobody there: %s", got)
		}
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if got := classicHandshake(context.Background(), plain.Listener.Addr().String(), "x.test"); got != probeUnknown {
		t.Errorf("no TLS: %s", got)
	}
}

func TestOtherSites(t *testing.T) {
	with := func(r readiness.Router, priority int64) readiness.Router { r.Priority = priority; return r }
	down := func(r readiness.Router) readiness.Router { r.Down = true; return r }
	site, all := with(route("film@file", "Host(`film.test`)", ""), 17), with(route("lost@file", "HostRegexp(`.+`)", ""), 5)
	tcp := route("any@file", "HostSNI(`*`)", "")
	tcp.Proto = "tcp"
	for name, tc := range map[string]struct {
		routers []readiness.Router
		want    string
	}{
		"alone":                         {[]readiness.Router{site}, "film:default:open"},
		"a catch-all below it":          {[]readiness.Router{site, all}, "film:default:open lost:default"},
		"a catch-all above it":          {[]readiness.Router{site, with(all, 99)}, "film:default lost:default"},
		"a catch-all with the same":     {[]readiness.Router{site, with(all, 17)}, "film:default lost:default"},
		"a catch-all of unknown weight": {[]readiness.Router{site, with(all, 0)}, "film:default lost:default"},
		"the whole-host route is off":   {[]readiness.Router{down(site), all}, "film:default lost:default"},
		"only a part of the host":       {[]readiness.Router{with(route("film@file", "Host(`film.test`) && PathPrefix(`/a`)", ""), 30), all}, "film:default lost:default"},
		"a part beside the whole":       {[]readiness.Router{site, with(route("api@file", "Host(`film.test`) && PathPrefix(`/a`)", ""), 30), all}, "api+film:default:open lost:default"},
		"TCP for every name":            {[]readiness.Router{site, tcp}, "any:default film:default:open"},
		"open, a catch-all below":       {[]readiness.Router{with(route("film@file", "Host(`film.test`)", "open"), 17), all}, "film:open lost:default"},
		"joined by a shared host":       {[]readiness.Router{route("a@file", "Host(`a.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`) || Host(`c.test`)", ""), route("c@file", "Host(`c.test`)", "")}, "a+b+c:default:open"},
		"two profiles on one host":      {[]readiness.Router{route("a@file", "Host(`a.test`)", "open"), route("b@file", "Host(`a.test`) && Path(`/x`)", "")}, "a+b:default"},
		"Docker":                        {[]readiness.Router{route("a@docker", "Host(`a.test`)", "")}, "a:default"},
		"a strict profile of its own":   {[]readiness.Router{route("a@file", "Host(`a.test`)", "hard")}, "a:strict"},
		"the one of Traefik Manager":    {[]readiness.Router{route("tm@file", "Host(`tm.test`)", ""), site}, "film:default:open"},
	} {
		var got []string
		for _, s := range wayOf(tc.routers).Sites([]string{"tm.test"}, nil) {
			text := strings.ReplaceAll(strings.Join(s.Routes, "+"), "@file", "")
			text = strings.ReplaceAll(text, "@docker", "") + ":" + s.State
			if s.CanOpen {
				text += ":open"
			}
			if s.CanClose {
				text += ":close"
			}
			if !s.CanOpen && !s.CanClose && s.Why == nil {
				t.Errorf("%s: %s has no reason", name, text)
			}
			got = append(got, text)
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
