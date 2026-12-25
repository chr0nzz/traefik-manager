package routes

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestADefinitionOthersUseInTheSameFileAsks(t *testing.T) {
	const file = `http:
  routers:
    web: {rule: a, service: s, middlewares: [m, own], tls: {options: o}}
    other: {rule: b, service: s, middlewares: [m], tls: {options: o}}
    alone: {rule: c, service: alone}
  services:
    s: {loadBalancer: {serversTransport: tr, servers: [{url: 'http://s'}]}}
    alone: {loadBalancer: {servers: [{url: 'http://c'}]}}
  serversTransports:
    tr: {insecureSkipVerify: false}
  middlewares:
    m: {headers: {browserXssFilter: true}}
    own: {headers: {frameDeny: true}}
tcp:
  routers:
    db: {rule: t, service: s}
  services:
    s: {loadBalancer: {servers: [{address: 'x:1'}]}}
tls:
  options:
    o: {minVersion: VersionTLS12}
`
	for _, way := range []struct{ name, file string }{{"plain", file}, {"as text", "# top\n" + strings.Replace(file, "    m: {", "    # why\n    m: {", 1)}} {
		for _, c := range []struct{ name, route, from, to, asks string }{
			{"middleware", "web", "browserXssFilter: true", "browserXssFilter: false", "m middlewares [other web]"},
			{"own middleware", "web", "frameDeny: true", "frameDeny: false", ""},
			{"service", "web", "http://s", "http://z", "s services [other web]"},
			{"transport", "web", "insecureSkipVerify: false", "insecureSkipVerify: true", "tr serversTransports [other web]"},
			{"options", "web", "VersionTLS12", "VersionTLS13", "o options [other web]"},
			{"own rule", "web", "rule: a", "rule: z", ""},
			{"own service", "alone", "http://c", "http://z", ""},
			{"service of the same name in another protocol", "db", "x:1", "z:1", ""},
			{"nothing", "web", "", "", ""},
		} {
			t.Run(way.name+"/"+c.name, func(t *testing.T) {
				b := newRawBox(t, way.file)
				view := b.get(c.route)
				edited := strings.Replace(view, c.from, c.to, 1)
				if c.from != "" && edited == view {
					t.Fatalf("%q is not in the view\n%s", c.from, view)
				}
				res := RawSave(b.env, c.route, RawSaveInput{Content: edited})
				if c.asks == "" {
					if !res.Writes() {
						t.Fatalf("asked: %+v", res.Reply)
					}
					return
				}
				if res.Writes() || res.Reply.Status != 409 || res.Reply.Code != "raw_shared_confirm" || res.Reply.Body["needsConfirm"] != true {
					t.Fatalf("did not ask: %+v", res.Reply)
				}
				list := res.Reply.Body["sharedChanges"].([]any)
				first := list[0].(map[string]any)
				used := first["usedBy"].(map[string]any)
				if got := fmt.Sprintf("%v %v %v", first["name"], first["kind"], used["routes"]); len(list) != 1 || got != c.asks || first["file"] != "dynamic.yml" {
					t.Errorf("asks for %v, want %s", list, c.asks)
				}
				same(t, b.read("dynamic.yml"), way.file)
				done := RawSave(b.env, c.route, RawSaveInput{Content: edited, ApplyShared: true})
				if !done.Writes() || done.Commit().Status != 200 || !strings.Contains(b.read("dynamic.yml"), c.to) {
					t.Errorf("not saved after the yes: %+v", done.Reply)
				}
			})
		}
	}
}

func TestADefinitionUsedFromAnotherFileAsks(t *testing.T) {
	b := newRawBox(t, "http:\n  routers:\n    web: {rule: a, service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
		"http:\n  routers:\n    far: {rule: b, service: s@file}\n")
	res := RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(b.get("web"), "http://s", "http://z", 1)})
	if res.Writes() || res.Reply.Code != "raw_shared_confirm" {
		t.Errorf("%+v", res.Reply)
	}
}

func TestAnOddRouteElsewhereDoesNotStopASave(t *testing.T) {
	const odd = "http:\n  routers:\n    odd: {rule: b, middlewares: [{x: 1}], service: [s], tls: {options: [o]}}\n  services:\n    odd: 5\n"
	src := "http:\n  routers:\n    web: {rule: a, service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
	b := newRawBox(t, src, odd)
	if res := RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(b.get("web"), "rule: a", "rule: z", 1)}); !res.Writes() {
		t.Errorf("another rule: %+v", res.Reply)
	}
	changed := strings.Replace(b.get("web"), "http://s", "http://z", 1)
	if res := RawSave(b.env, "web", RawSaveInput{Content: changed}); res.Writes() || res.Reply.Code != "raw_shared_confirm" {
		t.Errorf("another service: %+v", res.Reply)
	}
	if res := RawSave(b.env, "web", RawSaveInput{Content: changed, ApplyShared: true}); !res.Writes() {
		t.Errorf("after the yes: %+v", res.Reply)
	}
}

func TestIndirectUsersCount(t *testing.T) {
	disabled := func(key, router, service string) yamlrt.Map {
		v, _ := toYAMLValue(yamlDict(t, "router: "+router+"\nservice: "+service+"\n")).(yamlrt.Map)
		return yamlrt.Map{{Key: key, Value: append(yamlrt.Map{{Key: "protocol", Value: "http"}}, v...)}}
	}
	for _, c := range []struct {
		name, web, rest, other string
		static                 string
		disabled               yamlrt.Map
		live                   []string
		from, to, asks         string
	}{
		{name: "a chain", web: "service: s, middlewares: [m]", rest: "two: {rule: b, service: x, middlewares: [c]}", other: "middlewares:\n    c: {chain: {middlewares: [m@file]}}",
			from: "frameDeny: true", to: "frameDeny: false", asks: "m: two web"},
		{name: "a chain in a chain", web: "service: s, middlewares: [m]", rest: "two: {rule: b, service: x, middlewares: [d]}", other: "middlewares:\n    c: {chain: {middlewares: [m]}}\n    d: {chain: {middlewares: [c, d]}}",
			from: "frameDeny: true", to: "frameDeny: false", asks: "m: two web"},
		{name: "a chain nobody uses", web: "service: s, middlewares: [m]", other: "middlewares:\n    c: {chain: {middlewares: [m]}}", from: "frameDeny: true", to: "frameDeny: false"},
		{name: "a middleware of another provider", web: "service: s, middlewares: [m]", rest: "two: {rule: b, service: x, middlewares: [m@docker]}", from: "frameDeny: true", to: "frameDeny: false"},
		{name: "an entry point", web: "service: s, middlewares: [m], entryPoints: [int]", rest: "two: {rule: b, service: x, entryPoints: [web]}\n    three: {rule: b, service: x}\n    four: {rule: b, service: x, entryPoints: [int]}",
			static: "entryPoints:\n  web: {address: ':80', http: {middlewares: [m@file]}}\n  int: {address: ':81'}\n", from: "frameDeny: true", to: "frameDeny: false", asks: "m: three two web"},
		{name: "a disabled route", web: "service: s, middlewares: [m]", disabled: disabled("dynamic.yml::off", "{rule: b, service: x, middlewares: [m]}", "{}"), from: "frameDeny: true", to: "frameDeny: false", asks: "m: off web"},
		{name: "a disabled route of an agent", web: "service: s, middlewares: [m]", disabled: disabled("agent_a1::off", "{rule: b, service: x, middlewares: [m]}", "{}"), from: "frameDeny: true", to: "frameDeny: false"},
		{name: "a route of Docker", web: "service: s, middlewares: [m]", live: []string{"box@docker"}, from: "frameDeny: true", to: "frameDeny: false", asks: "m: box@docker web"},
		{name: "a weighted service", web: "service: s", rest: "two: {rule: b, service: w}", other: "services:\n    w: {weighted: {services: [{name: s, weight: 1}]}}", from: "http://s", to: "http://z", asks: "s: two web"},
		{name: "a mirror", web: "service: s", rest: "two: {rule: b, service: w}", other: "services:\n    w: {mirroring: {service: x, mirrors: [{name: s@file}]}}", from: "http://s", to: "http://z", asks: "s: two web"},
		{name: "a failover in a weighted one", web: "service: s", rest: "two: {rule: b, service: v}", other: "services:\n    w: {failover: {service: x, fallback: s}}\n    v: {weighted: {services: [{name: w}]}}", from: "http://s", to: "http://z", asks: "s: two web"},
		{name: "an error page", web: "service: s", rest: "two: {rule: b, service: x, middlewares: [e]}", other: "middlewares:\n    e: {errors: {status: ['500'], service: s, query: /}}", from: "http://s", to: "http://z", asks: "s: two web"},
		{name: "an error page in a chain", web: "service: s", rest: "two: {rule: b, service: x, middlewares: [c]}", other: "middlewares:\n    e: {errors: {status: ['500'], service: s, query: /}}\n    c: {chain: {middlewares: [e]}}", from: "http://s", to: "http://z", asks: "s: two web"},
		{name: "a disabled weighted service", web: "service: s", disabled: disabled("off", "{rule: b, service: w}", "{weighted: {services: [{name: s}]}}"), from: "http://s", to: "http://z", asks: "s: off web"},
		{name: "a transport of a weighted child", web: "service: s", rest: "two: {rule: b, service: w}", other: "services:\n    w: {weighted: {services: [{name: t}]}}\n    t: {loadBalancer: {serversTransport: tr@file, servers: []}}",
			from: "insecureSkipVerify: false", to: "insecureSkipVerify: true", asks: "tr: two web"},
	} {
		for _, note := range []string{"", "# top\n"} {
			for _, apart := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%v/%v", c.name, note != "", apart), func(t *testing.T) {
					web := note + "http:\n  routers:\n    web: {rule: a, " + c.web + "}\n"
					shared := "  services:\n    s: {loadBalancer: {serversTransport: tr, servers: [{url: 'http://s'}]}}\n    x: {loadBalancer: {servers: []}}\n  serversTransports:\n    tr: {insecureSkipVerify: false}\n  middlewares:\n    m: {headers: {frameDeny: true}}\n"
					rest := "http:\n"
					if c.rest != "" {
						rest += "  routers:\n    " + c.rest + "\n"
					}
					if c.other != "" {
						rest += "  " + c.other + "\n"
					}
					files := []string{web + shared, rest}
					if rest == "http:\n" {
						files = files[:1]
					}
					if apart {
						files = append([]string{web + "  services:\n    own: {loadBalancer: {servers: []}}\n", "http:\n" + shared}, files[1:]...)
					}
					b := newRawBox(t, files...)
					b.env.Disabled = c.disabled
					b.env.EntryPoints = func() ([]EntryPoint, bool) { return EntryPointsOf(c.static) }
					b.env.Live = func(proto string, names []string) []string { return c.live }
					view := b.get("web")
					edited := strings.Replace(view, c.from, c.to, 1)
					if edited == view {
						t.Skipf("%q is not in the view", c.from)
					}
					res := RawSave(b.env, "web", RawSaveInput{Content: edited})
					wantsAsk := c.asks
					if apart && wantsAsk == "" {
						wantsAsk = strings.SplitN(map[string]string{"frameDeny: true": "m", "http://s": "s"}[c.from], " ", 2)[0] + ": web"
					}
					if wantsAsk == "" {
						if !res.Writes() {
							t.Fatalf("asked: %+v", res.Reply)
						}
						return
					}
					if res.Writes() || res.Reply.Code != "raw_shared_confirm" {
						t.Fatalf("did not ask: %+v", res.Reply)
					}
					first := res.Reply.Body["sharedChanges"].([]any)[0].(map[string]any)
					routes := fmt.Sprint(first["usedBy"].(map[string]any)["routes"])
					if got := fmt.Sprintf("%v: %s", first["name"], strings.Trim(routes, "[]")); got != wantsAsk {
						t.Errorf("asks for %q, want %q", got, wantsAsk)
					}
				})
			}
		}
	}
}

func TestTheQuestionNamesTenRoutesAndCountsAll(t *testing.T) {
	for _, n := range []int{1, 9, 10, 11, 30} {
		src := "http:\n  routers:\n    web: {rule: a, middlewares: [m], service: s}\n" + "  middlewares:\n    m: {headers: {frameDeny: true}}\n  services:\n    s: {loadBalancer: {servers: []}}\n"
		var more strings.Builder
		for i := range n - 1 {
			fmt.Fprintf(&more, "    r%02d: {rule: b, middlewares: [m], service: s}\n", i)
		}
		src = strings.Replace(src, "  middlewares:\n    m:", more.String()+"  middlewares:\n    m:", 1)
		b := newRawBox(t, src, "http:\n  routers:\n    other: {rule: c, middlewares: [m], service: s}\n")
		res := RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(b.get("web"), "frameDeny: true", "frameDeny: false", 1)})
		if res.Reply.Code != "raw_shared_confirm" {
			t.Fatalf("%d routes: %+v", n, res.Reply)
		}
		used := res.Reply.Body["sharedChanges"].([]any)[0].(map[string]any)["usedBy"].(map[string]any)
		if got := len(used["routes"].([]any)); used["count"] != n+1 || got != min(n+1, 10) {
			t.Errorf("%d routes: %v, %d named", n+1, used["count"], got)
		}
	}
}

func TestTheDefaultProfileIsUsedByRoutesWithoutTheirOwn(t *testing.T) {
	const static = "entryPoints:\n  tls: {address: ':443', http: {tls: {}}}\n  own: {address: ':444', http: {tls: {options: o@file}}}\n  web: {address: ':80'}\n"
	const rest = `
    plain: {rule: b, service: s, entryPoints: [web]}
    open: {rule: b, service: s, tls: {}}
    named: {rule: b, service: s, tls: {options: o}}
    byname: {rule: b, service: s, tls: {options: default@file}}
    point: {rule: b, service: s, entryPoints: [tls]}
    pointown: {rule: b, service: s, entryPoints: [own]}
`
	const tcp = "tcp:\n  routers:\n    db: {rule: t, service: d, tls: {}}\n    through: {rule: t, service: d, tls: {passthrough: true}}\n    raw: {rule: t, service: d}\n"
	const tls = "tls:\n  options:\n    default: {clientAuth: {clientAuthType: RequireAndVerifyClientCert, caFiles: [ca.pem]}}\n    o: {minVersion: VersionTLS12}\n"
	src := "http:\n  routers:\n    web: {rule: a, service: s, tls: {options: default}}" + rest + tcp
	users := func(res *RawSaveResult) string {
		t.Helper()
		if res.Writes() || res.Reply.Code != "raw_shared_confirm" {
			t.Fatalf("did not ask: %+v", res.Reply)
		}
		first := res.Reply.Body["sharedChanges"].([]any)[0].(map[string]any)["usedBy"].(map[string]any)
		return fmt.Sprint(first["count"], first["routes"])
	}
	for _, note := range []string{"", "# top\n"} {
		b := newRawBox(t, note+src+tls)
		b.env.EntryPoints = func() ([]EntryPoint, bool) { return EntryPointsOf(static) }
		edited := "http:\n  routers:\n    web: {rule: a, service: s, tls: {options: default}}\ntls:\n  options:\n    default: {minVersion: VersionTLS12}\n"
		if got := users(RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(edited, "service: s", "service: api@internal", 1)})); got != "5 [byname db open point web]" {
			t.Errorf("change: %s", got)
		}
		b = newRawBox(t, note+src)
		b.env.EntryPoints = func() ([]EntryPoint, bool) { return EntryPointsOf(static) }
		if got := users(RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(edited, "service: s", "service: api@internal", 1)})); got != "5 [byname db open point web]" {
			t.Errorf("a new one: %s", got)
		}
	}
}

func TestAStaticConfigNobodyCanReadMayUseIt(t *testing.T) {
	src := "http:\n  routers:\n    web: {rule: a, middlewares: [m], service: s}\n  middlewares:\n    m: {headers: {frameDeny: true}}\n  services:\n    s: {loadBalancer: {servers: []}}\n"
	for _, known := range []bool{true, false} {
		b := newRawBox(t, src)
		b.env.EntryPoints = func() ([]EntryPoint, bool) { return nil, known }
		res := RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(b.get("web"), "frameDeny: true", "frameDeny: false", 1)})
		if known != res.Writes() || !known && res.Reply.Code != "raw_shared_confirm" {
			t.Errorf("known %v: writes %v, %+v", known, res.Writes(), res.Reply)
		}
	}
}

func TestAFileThatCannotBeReadMayUseIt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	src := "http:\n  routers:\n    web: {rule: a, service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
	for text, asks := range map[string]bool{"http: {}\n": true, "http: [\n": false} {
		b := newRawBox(t, src, text)
		if asks {
			os.Chmod(b.env.Paths[1], 0)
		}
		res := RawSave(b.env, "web", RawSaveInput{Content: strings.Replace(b.get("web"), "http://s", "http://z", 1)})
		if res.Writes() == asks {
			t.Errorf("%q: %+v", text, res.Reply)
		}
	}
}

func TestALiveNameThatCannotBeCheckedIsNotFree(t *testing.T) {
	er := newEditRun(editEnv(t, nil))
	big := "http:\n  routers:\n" + strings.Repeat("    r: {rule: a}\n", 2000)
	er.r.budget = NewBudgetOf(int64(len(big)))
	if live, known := er.liveIn(big, "http", "web"); live || known {
		t.Errorf("live %v, known %v", live, known)
	}
	if res := er.liveTwin("web", "http", [][2]string{{"/x/b.yml", big}}, nil); res == nil || res.Status != 409 || res.Body["code"] != "raw_name_unchecked" {
		t.Errorf("%+v", res)
	}
}
