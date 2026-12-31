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

func TestFindingTheOwnRoute(t *testing.T) {
	tcp := func(rule string, through bool) readiness.Router {
		return readiness.Router{Name: "t@file", Rule: rule, Proto: "tcp", TLS: true, Passthrough: through, EntryPoints: []string{"websecure"}}
	}
	for name, tc := range map[string]struct {
		hosts       []string
		routers     []readiness.Router
		state, keep string
		label       string
	}{
		"plain":                        {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", "")}, "keep", "tm", ""},
		"other case and a dot":         {[]string{"TM.test."}, []readiness.Router{route("tm@file", "Host(`Tm.Test`)", "default")}, "keep", "tm", ""},
		"by address":                   {[]string{"192.168.1.5", "::1"}, []readiness.Router{route("tm@file", "Host(`tm.test`)", "")}, "none", "", ""},
		"another host only":            {nil, []readiness.Router{route("a@file", "Host(`a.test`)", "")}, "none", "", ""},
		"negated host":                 {nil, []readiness.Router{route("a@file", "!Host(`tm.test`)", "")}, "none", "", ""},
		"without TLS":                  {nil, []readiness.Router{{Name: "tm@file", Rule: "Host(`tm.test`)", Proto: "http", EntryPoints: []string{"web"}}}, "none", "", ""},
		"two routes on the host":       {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("api@file", "Host(`tm.test`) && Path(`/x`)", "")}, "keep", "tm api", ""},
		"a second host brings another": {nil, []readiness.Router{route("tm@file", "Host(`tm.test`) || Host(`b.test`)", ""), route("b@file", "Host(`b.test`)", "")}, "keep", "tm b", ""},
		"another entry point":          {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("in@file", "Host(`tm.test`)", "x@file", "internal")}, "keep", "tm", ""},
		"the other has a profile":      {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("x@file", "Host(`tm.test`) && Path(`/x`)", "mtls@file")}, "blocked", "", ""},
		"conflict already":             {nil, []readiness.Router{route("websecure-conflicted-tm@file", "Host(`tm.test`)", "a@file")}, "blocked", "", ""},
		"a profile of its own":         {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", "a@file")}, "open", "", ""},
		"its own profile is strict":    {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", "hard@file")}, "blocked", "", ""},
		"docker label":                 {nil, []readiness.Router{route("tm@docker", "Host(`tm.test`)", "")}, "blocked", "", "traefik.http.routers.tm.tls.options=tm-compatible@file"},
		"kubernetes":                   {nil, []readiness.Router{route("tm@kubernetescrd", "Host(`tm.test`)", "")}, "blocked", "", ""},
		"file route and docker route":  {nil, []readiness.Router{route("tm@file", "Host(`tm.test`)", ""), route("tm@docker", "Host(`tm.test`) && Path(`/a`)", "")}, "blocked", "", "traefik.http.routers.tm.tls.options=tm-compatible@file"},
		"pattern":                      {nil, []readiness.Router{route("all@file", "HostRegexp(`^.+\\.test$`)", "")}, "blocked", "", ""},
		"pattern beside its own":       {nil, []readiness.Router{route("all@file", "HostRegexp(`^.+\\.test$`)", ""), route("tm@file", "Host(`tm.test`)", "")}, "keep", "tm", ""},
		"in a file nobody edits":       {nil, []readiness.Router{route("far@file", "Host(`tm.test`)", "")}, "blocked", "", ""},
		"named by its entry point":     {nil, []readiness.Router{route("websecure-tm@file", "Host(`tm.test`)", "")}, "keep", "tm", ""},
		"passthrough":                  {nil, []readiness.Router{tcp("HostSNI(`tm.test`)", true)}, "open", "", ""},
		"TCP with TLS":                 {nil, []readiness.Router{tcp("HostSNI(`tm.test`)", false)}, "blocked", "", ""},
	} {
		hosts := tc.hosts
		if hosts == nil {
			hosts = []string{"tm.test"}
		}
		own := findOwn(tc.routers, cleanHosts(hosts...), map[string]bool{"tm": true, "api": true, "b": true, "x": true, "all": true}, func(p string) bool { return p == "hard" })
		if own.State != tc.state || strings.Join(own.Names, " ") != tc.keep || own.Label != tc.label || (own.State == ownBlocked) != (own.Why != nil) {
			t.Errorf("%s: %+v", name, own)
		}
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
