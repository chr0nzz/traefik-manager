package routesapi

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/readiness"
)

func route(name, rule, options string, points ...string) readiness.Router {
	if len(points) == 0 {
		points = []string{"websecure"}
	}
	return readiness.Router{Name: name, Rule: rule, Proto: "http", TLS: true, Options: options, EntryPoints: points}
}

func TestJudgingTheWay(t *testing.T) {
	on := func(r readiness.Router, priority int64) readiness.Router { r.Priority = priority; return r }
	tcp := func(rule string, through bool, points ...string) readiness.Router {
		r := route("t@file", rule, "", points...)
		r.Proto, r.Passthrough = "tcp", through
		return r
	}
	tm := route("tm@file", "Host(`tm.test`)", "")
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
		"TCP for every name":              {"", []readiness.Router{tcp("HostSNI(`*`)", false)}, "blocked", ""},
		"TCP by pattern":                  {"", []readiness.Router{tcp("HostSNIRegexp(`^tm`)", false)}, "blocked", ""},
		"TCP for every name beside it":    {"", []readiness.Router{tcp("HostSNI(`*`)", false), tm}, "keep", "tm"},
		"TCP for the name":                {"", []readiness.Router{tcp("HostSNI(`tm.test`)", false)}, "blocked", ""},
		"passthrough":                     {"", []readiness.Router{tcp("HostSNI(`tm.test`)", true)}, "open", ""},
		"passthrough elsewhere":           {"", []readiness.Router{tcp("HostSNI(`tm.test`)", true, "a"), tm}, "keep", "tm"},
		"open profile elsewhere":          {"", []readiness.Router{route("a@file", "Host(`tm.test`)", "open@file", "a"), tm}, "keep", "tm"},
		"strict elsewhere":                {"", []readiness.Router{route("a@file", "Host(`tm.test`)", "hard@file", "a"), tm}, "blocked", ""},
		"two routes on the host":          {"", []readiness.Router{tm, route("api@file", "Host(`tm.test`) && Path(`/x`)", "")}, "keep", "api tm"},
		"a second host brings another":    {"", []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`)", "")}, "keep", "b tm"},
		"the second host has a profile":   {"", []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`)", "open@file")}, "blocked", ""},
		"the other has a profile":         {"", []readiness.Router{tm, route("x@file", "Host(`tm.test`) && Path(`/x`)", "open@file")}, "blocked", ""},
		"the other is kept already":       {"", []readiness.Router{tm, route("x@file", "Host(`tm.test`) && Path(`/x`)", "tm-compatible@file")}, "keep", "tm"},
		"conflict already":                {"", []readiness.Router{route("websecure-conflicted-tm@file", "Host(`tm.test`)", "a@file")}, "blocked", ""},
		"kept":                            {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "tm-compatible@file")}, "open", ""},
		"a profile of its own":            {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "open@file")}, "open", ""},
		"its own profile is strict":       {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "hard@file")}, "blocked", ""},
		"a profile nobody can read":       {"", []readiness.Router{route("tm@file", "Host(`tm.test`)", "x@kubernetescrd")}, "blocked", ""},
		"docker":                          {"", []readiness.Router{route("tm@docker", "Host(`tm.test`)", "")}, "blocked", ""},
		"in a file nobody edits":          {"", []readiness.Router{route("far@file", "Host(`tm.test`)", "")}, "blocked", ""},
		"named by its entry point":        {"", []readiness.Router{route("websecure-tm@file", "Host(`tm.test`)", "")}, "keep", "tm"},
		"a pattern above it":              {"", []readiness.Router{on(tm, 15), on(route("all@file", "HostRegexp(`^.+\\.test$`)", ""), 26)}, "blocked", ""},
		"a pattern below it":              {"", []readiness.Router{on(tm, 15), on(route("all@file", "PathPrefix(`/`)", ""), 1)}, "keep", "tm"},
		"a pattern below half of it":      {"", []readiness.Router{on(route("tm@file", "Host(`tm.test`) && Path(`/x`)", ""), 30), on(route("all@file", "PathPrefix(`/`)", ""), 1)}, "blocked", ""},
		"a pattern of unknown weight":     {"", []readiness.Router{tm, route("all@file", "PathPrefix(`/`)", "")}, "blocked", ""},
		"kept, but a pattern above it":    {"", []readiness.Router{on(route("tm@file", "Host(`tm.test`)", "tm-compatible@file"), 15), on(route("all@file", "HostRegexp(`.+`)", ""), 26)}, "blocked", ""},
		"without TLS":                     {"", []readiness.Router{{Name: "tm@file", Rule: "Host(`tm.test`)", Proto: "http", EntryPoints: []string{"web"}}}, "none", ""},
	} {
		j := newWayJudge(tc.routers, map[string]bool{"tm": true, "api": true, "b": true, "x": true, "all": true, "a": true}, func(p string) string {
			return map[string]string{"hard": "strict", "open": "classic", "tm-compatible": "default"}[p]
		})
		hosts := "tm.test"
		if tc.hosts != "" {
			hosts = tc.hosts
		}
		own, _ := j.find(ownInput{used: cleanHosts(hosts)})
		if own.State != tc.state || strings.Join(own.Names, " ") != tc.keep || (own.State == ownBlocked) != (own.Why != nil) {
			t.Errorf("%s: %+v", name, own)
		}
	}
}

func TestOtherRoutesThatLeadHere(t *testing.T) {
	j := newWayJudge([]readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("two@file", "Host(`two.test`)", ""), route("three@docker", "Host(`three.test`)", "")}, map[string]bool{"tm": true, "two": true}, func(string) string { return "" })
	own, also := j.find(ownInput{used: []string{"tm.test"}, leading: []string{"tm.test", "two.test", "three.test"}})
	if own.State != ownKeep || len(also) != 2 || also[0].Names[0] != "two" || also[1].State != ownBlocked {
		t.Errorf("%+v %+v", own, also)
	}
	own, also = j.find(ownInput{leading: []string{"three.test", "tm.test"}})
	if own.State != ownKeep || own.Routes[0] != "tm@file" || len(also) != 1 {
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
