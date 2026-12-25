package routes

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type jsonValue struct{ v any }

func (p *jsonValue) UnmarshalJSON(raw []byte) (err error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	p.v, err = flaskjson.DecodeValue(dec)
	return err
}

func walkDict(t *testing.T, v any) *Dict {
	t.Helper()
	c, err := Convert(v)
	if err != nil {
		t.Fatal(err)
	}
	return asDict(c)
}

func yamlDict(t *testing.T, text string) *Dict {
	t.Helper()
	p, err := ParseText("f.yml", text)
	if err != nil || p.Error != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	return p.Display
}

func apply(cfg *Dict, refs []mwRef, name, next string) bool {
	changed := false
	for _, ref := range refs {
		list, hit := retarget(ref.list, name, next)
		if !hit {
			continue
		}
		changed = true
		d := cfg
		for _, k := range ref.path {
			d = asDict(d.M[k])
		}
		if len(list) == 0 {
			d.Delete(ref.key)
		} else {
			d.Set(ref.key, list)
		}
	}
	return changed
}

func TestMiddlewareUsersLikeV1(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "mwuse.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Uses []struct {
			Proto, Name, New string
			Configs, After   []jsonValue
			Users            []string
			Changed          []bool
		}
		Live []struct {
			Answer jsonValue
			Users  []string
		}
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	used := 0
	for i, c := range v.Uses {
		var configs []*Dict
		for _, x := range c.Configs {
			configs = append(configs, walkDict(t, x.v))
		}
		u := usersOf(configs, nil, "", c.Proto, c.Name)
		if !slices.Equal(u.Routes, c.Users) {
			t.Errorf("%d %s %s: %v, v1 %v", i, c.Proto, c.Name, u.Routes, c.Users)
		}
		if len(c.Users) > 0 {
			used++
		}
		for j, cfg := range configs {
			changed := apply(cfg, routerRefs(cfg, c.Proto), c.Name, c.New)
			if want := walkDict(t, c.After[j].v); changed != c.Changed[j] || !reflect.DeepEqual(Plain(cfg), Plain(want)) {
				t.Errorf("%d %s %s to %q:\n got %v\nwant %v", i, c.Proto, c.Name, c.New, Plain(cfg), Plain(want))
			}
		}
	}
	if used < 500 {
		t.Errorf("only %d walks with users", used)
	}
	for _, c := range v.Live {
		if got := LiveMiddlewareUsers(c.Answer.v, "auth"); !slices.Equal(got, c.Users) {
			t.Errorf("live %v: %v, v1 %v", c.Answer.v, got, c.Users)
		}
	}
}

const usesFile = `
http:
  routers:
    plain: {middlewares: [auth, compress]}
    named: {middlewares: ["auth@file"]}
    docker: {middlewares: ["auth@docker", compress]}
    near: {middlewares: [auth-2, Auth]}
    chained: {middlewares: [secure]}
    deep: {middlewares: ["outer@file"]}
    looped: {middlewares: [ring-a]}
  middlewares:
    auth: {basicAuth: {users: [x]}}
    compress: {compress: {}}
    secure: {chain: {middlewares: [compress, auth]}}
    outer: {Chain: {Middlewares: ["secure@file"]}}
    foreign: {chain: {middlewares: ["auth@docker"]}}
    ring-a: {chain: {middlewares: [ring-b]}}
    ring-b: {chain: {middlewares: [ring-a, compress]}}
tcp:
  routers:
    db: {middlewares: [auth]}
    db2: {middlewares: ["auth@docker"]}
  middlewares:
    auth: {ipAllowList: {sourceRange: [10.0.0.0/8]}}
`

const disabledText = `
off: {protocol: http, router: {middlewares: [auth]}}
"b.yml::off2": {router: {middlewares: ["auth@file"]}}
"agent_x.yml::off3": {protocol: http, router: {middlewares: [secure]}}
agent_local: {protocol: http, router: {middlewares: [auth]}}
off4: {protocol: http, router: {middlewares: ["auth@docker"]}}
offtcp: {protocol: tcp, router: {middlewares: [auth]}}
"agent_a1::remote": {protocol: http, router: {middlewares: [auth]}}
"agent_a1::f.yml::remote2": {protocol: http, router: {middlewares: [auth]}}
"agent_a2::other": {protocol: http, router: {middlewares: [auth]}}
broken: text
`

func TestMiddlewareUsersFollowTraefik(t *testing.T) {
	cfg, disabled := yamlDict(t, usesFile), yamlDict(t, disabledText)
	for _, c := range []struct {
		agent, proto, name                 string
		routes, disabledKeys, chains, open string
	}{
		{"", "http", "auth", "agent_local named off off2 plain", "agent_local b.yml::off2 off", "secure", "agent_local chained deep named off off2 off3 plain"},
		{"", "tcp", "auth", "db offtcp", "offtcp", "", "db offtcp"},
		{"", "http", "compress", "docker plain", "", "ring-b secure", ""},
		{"", "http", "secure", "chained off3", "agent_x.yml::off3", "outer", "chained deep off3"},
		{"", "http", "outer", "deep", "", "", "deep"},
		{"", "http", "ring-a", "looped", "", "ring-b", ""},
		{"", "http", "foreign", "", "", "", ""},
		{"", "http", "auth@docker", "", "", "", ""},
		{"", "http", "auth@file", "", "", "", ""},
		{"", "http", "gone", "", "", "", ""},
		{"a1", "http", "auth", "named plain remote remote2", "agent_a1::f.yml::remote2 agent_a1::remote", "secure", "chained deep named plain remote remote2"},
	} {
		u := usersOf([]*Dict{cfg}, disabled, c.agent, c.proto, c.name)
		got := fmt.Sprintf("%v %v %v %v", u.Routes, u.Disabled, u.Chains, u.Opens)
		if want := fmt.Sprintf("[%s] [%s] [%s] [%s]", c.routes, c.disabledKeys, c.chains, c.open); got != want {
			t.Errorf("%s %s:\n got %s\nwant %s", c.proto, c.name, got, want)
		}
		if u.Any() != (c.routes+c.chains != "") {
			t.Errorf("%s: any %v", c.name, u.Any())
		}
	}
	if got := definedIn([]*Dict{yamlDict(t, "{}"), cfg}, "auth"); !slices.Equal(got, []string{"http", "tcp"}) {
		t.Errorf("auth is defined in %v", got)
	}
	if got := definedIn([]*Dict{cfg}, "secure"); !slices.Equal(got, []string{"http"}) {
		t.Errorf("secure is defined in %v", got)
	}
}

func TestForceDeleteLeavesOtherRoutesAlone(t *testing.T) {
	cfg := yamlDict(t, usesFile)
	before := map[string]any{}
	all := func() map[string]any {
		out := map[string]any{}
		for _, proto := range []string{"http", "tcp"} {
			for _, ref := range append(routerRefs(cfg, proto), chainRefs(cfg, proto)...) {
				out[strings.Join(ref.path, ".")] = fmt.Sprint(ref.list)
			}
		}
		return out
	}
	before = all()
	apply(cfg, append(routerRefs(cfg, "http"), chainRefs(cfg, "http")...), "auth", "")
	after := all()
	want := map[string]any{"http.routers.plain": "[compress]", "http.routers.named": nil, "http.middlewares.secure.chain": "[compress]"}
	for k, v := range before {
		w, listed := want[k]
		if !listed {
			w = v
		}
		if after[k] != w {
			t.Errorf("%s: %v, want %v", k, after[k], w)
		}
	}
}

func TestEveryGuardTypeOpensItsRoutes(t *testing.T) {
	for _, kind := range []string{"basicAuth", "digestAuth", "forwardAuth", "ipAllowList", "ipWhiteList", "basicauth"} {
		cfg := yamlDict(t, "http:\n  routers: {r: {middlewares: [m]}}\n  middlewares: {m: {"+kind+": {a: b}}}\n")
		if u := usersOf([]*Dict{cfg}, nil, "", "http", "m"); !slices.Equal(u.Opens, []string{"r"}) {
			t.Errorf("%s opens %v", kind, u.Opens)
		}
	}
}

func TestOddReferencesGoToV1(t *testing.T) {
	for _, list := range []string{"text", "{a: b}", "5", "[[a]]", "[{a: b}]"} {
		for _, text := range []string{"http: {routers: {r: {middlewares: " + list + "}}}\n", "http: {middlewares: {m: {chain: {middlewares: " + list + "}}}}\n"} {
			cfg := yamlDict(t, text)
			err := func() (err error) {
				defer guard(&err, nil)
				usersOf([]*Dict{cfg}, nil, "", "http", "a")
				return nil
			}()
			if err == nil {
				t.Errorf("%s was read", strings.TrimSpace(text))
			}
		}
	}
}

func TestLongChainsStayLinear(t *testing.T) {
	const n = 20000
	defs, routers := NewDict(), NewDict()
	for i := range n {
		chain := NewDict()
		chain.Set("middlewares", []any{fmt.Sprintf("m%d", i+1)})
		def := NewDict()
		def.Set("chain", chain)
		def.Set("basicAuth", true)
		defs.Set(fmt.Sprintf("m%d", i), def)
		r := NewDict()
		r.Set("middlewares", []any{fmt.Sprintf("m%d", i)})
		routers.Set(fmt.Sprintf("r%d", i), r)
	}
	block, cfg := NewDict(), NewDict()
	block.Set("middlewares", defs)
	block.Set("routers", routers)
	cfg.Set("http", block)
	start := time.Now()
	if u := usersOf([]*Dict{cfg}, nil, "", "http", fmt.Sprintf("m%d", n-1)); len(u.Opens) != n {
		t.Errorf("%d routes open", len(u.Opens))
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestLiveUsersIgnoreOtherTypes(t *testing.T) {
	if got := LiveMiddlewareUsers([]any{yamlrt.Map{{Key: "name", Value: int64(5)}, {Key: "usedBy", Value: []any{"a@docker"}}}}, "5"); len(got) != 0 {
		t.Errorf("%v", got)
	}
}

func TestChainsCountAloneAndOnlyInHTTP(t *testing.T) {
	const chain = ":\n  middlewares: {a: {compress: {}}, c: {chain: {middlewares: [a]}}}\n"
	if u := usersOf([]*Dict{yamlDict(t, "http"+chain)}, nil, "", "http", "a"); !u.Any() || len(u.Routes) != 0 || !slices.Equal(u.Chains, []string{"c"}) {
		t.Errorf("http: %+v", u)
	}
	if u := usersOf([]*Dict{yamlDict(t, "tcp"+chain)}, nil, "", "tcp", "a"); u.Any() {
		t.Errorf("tcp: %+v", u)
	}
}
