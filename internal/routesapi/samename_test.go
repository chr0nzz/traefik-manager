package routesapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var allTypes = []string{"http", "tcp", "udp"}

func block(proto, service, more string) string {
	rule, server := "", "address: 10.0.0.1:53"
	switch proto {
	case "http":
		rule, server = "      rule: Host(`web.example.com`)\n", "url: http://10.0.0.1:80"
	case "tcp":
		rule = "      rule: HostSNI(`*`)\n"
	}
	return proto + ":\n  routers:\n    # note of " + proto + "\n    web:\n" + rule + "      entryPoints: [" + proto + "]\n      service: " + service +
		"\n" + more + "  services:\n    " + service + ":\n      loadBalancer:\n        servers:\n          - " + server + "\n"
}

func sameNames(separate bool, types ...string) string {
	out := ""
	for _, t := range types {
		service := "web"
		if separate {
			service = "web-" + t
		}
		out += block(t, service, "")
	}
	return out
}

type samePlace struct {
	*helpGate
	t      *testing.T
	agent  *fileAgent
	prefix string
}

func onBoth(t *testing.T, run func(t *testing.T, p *samePlace)) {
	for _, side := range []string{"host", "agent"} {
		t.Run(side, func(t *testing.T) {
			f := newFileAgent(t, false, "dynamic.yml", "", "other.yml", "")
			p := &samePlace{helpGate: agentGate(t, map[string]string{"a1": f.srv.URL}), t: t}
			if side == "agent" {
				p.agent, p.prefix = f, "agent_a1::"
			}
			p.env["CONFIG_PATHS"] = p.cfg + "," + filepath.Join(p.dir, "other.yml")
			p.write("dynamic.yml", "")
			p.write("other.yml", "")
			run(t, p)
		})
	}
}

func (p *samePlace) write(name, text string) {
	if p.agent != nil {
		p.agent.files[name] = text
		return
	}
	if err := os.WriteFile(filepath.Join(p.dir, name), []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *samePlace) text(name string) string {
	if p.agent != nil {
		return p.agent.files[name]
	}
	b, _ := os.ReadFile(filepath.Join(p.dir, name))
	return string(b)
}

func (p *samePlace) section(name, proto string) map[string]any {
	p.t.Helper()
	var all map[string]map[string]any
	if err := yaml.Unmarshal([]byte(p.text(name)), &all); err != nil {
		p.t.Fatalf("%v\n%s", err, p.text(name))
	}
	return all[proto]
}

func (p *samePlace) names(name, proto, kind string) []string {
	p.t.Helper()
	m, _ := p.section(name, proto)[kind].(map[string]any)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func (p *samePlace) saved(name, proto string) string {
	router, service := "rule: x", "url: http://kept"
	if proto != "http" {
		service = "address: kept:1"
	}
	return "'" + p.prefix + name + "': {protocol: " + proto + ", router: {" + router + ", service: kept-" + proto + "}, service: {loadBalancer: {servers: [{" +
		service + "}]}}, configFile: dynamic.yml}"
}

func (p *samePlace) disabled() map[string]string {
	b, _ := readSettings(p.settings)
	var s struct {
		Disabled map[string]struct{ Protocol string } `yaml:"disabled_routes"`
	}
	yaml.Unmarshal(b, &s)
	out := map[string]string{}
	for k, v := range s.Disabled {
		out[strings.TrimPrefix(k, p.prefix)] = v.Protocol
	}
	return out
}

func (p *samePlace) state() string {
	b, _ := readSettings(p.settings)
	return p.text("dynamic.yml") + "\n===\n" + p.text("other.yml") + "\n===\n" + string(b)
}

func (p *samePlace) save(id, proto string, more ...string) *httptest.ResponseRecorder {
	f := url.Values{"isEdit": {"true"}, "originalId": {id}, "serviceName": {"web"}, "protocol": {proto}, "configFile": {"dynamic.yml"},
		"httpRule": {"Host(`new.example.com`)"}, "tcpRule": {"HostSNI(`new.example.com`)"}, "certResolver": {"__disabled__", "__disabled__"},
		"entryPoints": {"new", "new"}, "udpEntryPoint": {"new"}, "scheme": {"http"}, "passHostHeader": {"true"},
		"targetIp": {"10.0.0.9", "10.0.0.9", "10.0.0.9"}, "targetPort": {"99", "99", "99"}}
	for i := 0; i < len(more); i += 2 {
		f.Set(more[i], more[i+1])
	}
	if p.agent != nil {
		f.Set("agent_id", "a1")
	}
	return p.do("POST", "/save", f.Encode(), formHeaders)
}

func (p *samePlace) toggle(id string, enable bool, proto string) *httptest.ResponseRecorder {
	body := map[string]any{"enable": enable}
	if proto != "" {
		body["protocol"] = proto
	}
	if p.agent != nil {
		body["agent_id"] = "a1"
	}
	b, _ := json.Marshal(body)
	return p.do("POST", "/api/routes/"+id+"/toggle", string(b), nil)
}

func (p *samePlace) code(w *httptest.ResponseRecorder, want int) {
	p.t.Helper()
	if w.Code != want {
		p.t.Fatalf("answer %d, not %d: %s", w.Code, want, w.Body)
	}
}

func (p *samePlace) refused(w *httptest.ResponseRecorder, want int, before string, texts ...string) {
	p.t.Helper()
	p.code(w, want)
	for _, text := range texts {
		if !strings.Contains(w.Body.String(), text) {
			p.t.Errorf("%q is not in %s", text, w.Body)
		}
	}
	if now := p.state(); now != before {
		p.t.Errorf("something changed\n%s\nbefore\n%s", now, before)
	}
}

func (p *samePlace) othersStay(name, proto string, was map[string]map[string]any) {
	p.t.Helper()
	for t, section := range was {
		if t == proto {
			continue
		}
		if now := p.section(name, t); !reflect.DeepEqual(now, section) {
			p.t.Errorf("%s changed: %v, was %v", t, now, section)
		}
		if !strings.Contains(p.text(name), "# note of "+t) {
			p.t.Errorf("the comment of %s is gone\n%s", t, p.text(name))
		}
	}
}

func (p *samePlace) sections(name string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, t := range allTypes {
		if s := p.section(name, t); s != nil {
			out[t] = s
		}
	}
	return out
}

func eachTwin(t *testing.T, run func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any)) {
	for _, types := range [][]string{{"http", "tcp"}, {"http", "udp"}, {"tcp", "udp"}, allTypes} {
		for _, separate := range []bool{false, true} {
			for _, proto := range types {
				t.Run(fmt.Sprintf("%s of %s own services %v", proto, strings.Join(types, " "), separate), func(t *testing.T) {
					onBoth(t, func(t *testing.T, p *samePlace) {
						p.write("dynamic.yml", sameNames(separate, types...))
						run(t, p, proto, p.sections("dynamic.yml"))
					})
				})
			}
		}
	}
}

func sentOrNot(proto string) [][]string { return [][]string{{"originalProtocol", proto}, nil} }

func TestAnEditInPlaceTouchesOneRoute(t *testing.T) {
	for i := range 2 {
		eachTwin(t, func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any) {
			services := p.names("dynamic.yml", proto, "services")
			p.code(p.save("dynamic.yml::web", proto, sentOrNot(proto)[i]...), 200)
			p.othersStay("dynamic.yml", proto, was)
			if now := p.names("dynamic.yml", proto, "services"); !reflect.DeepEqual(now, services) {
				t.Errorf("services %v, were %v", now, services)
			}
			if !strings.Contains(fmt.Sprint(p.section("dynamic.yml", proto)), "10.0.0.9:99") {
				t.Errorf("not saved\n%s", p.text("dynamic.yml"))
			}
		})
	}
}

func TestARenameTouchesOneRoute(t *testing.T) {
	for i := range 2 {
		eachTwin(t, func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any) {
			p.code(p.save("dynamic.yml::web", proto, append([]string{"serviceName", "fresh"}, sentOrNot(proto)[i]...)...), 200)
			p.othersStay("dynamic.yml", proto, was)
			if now := p.names("dynamic.yml", proto, "routers"); !reflect.DeepEqual(now, []string{"fresh"}) {
				t.Errorf("routers %v", now)
			}
			if now := p.names("dynamic.yml", proto, "services"); len(now) != 1 {
				t.Errorf("services %v", now)
			}
		})
	}
}

func TestAMoveTouchesOneRoute(t *testing.T) {
	for i := range 2 {
		eachTwin(t, func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any) {
			p.code(p.save("dynamic.yml::web", proto, append([]string{"configFile", "other.yml"}, sentOrNot(proto)[i]...)...), 200)
			p.othersStay("dynamic.yml", proto, was)
			if s := p.section("dynamic.yml", proto); len(s) != 0 {
				t.Errorf("left behind %v", s)
			}
			for _, x := range allTypes {
				want := []string{}
				if x == proto {
					want = []string{"web"}
				}
				if now := p.names("other.yml", x, "routers"); !reflect.DeepEqual(now, want) {
					t.Errorf("%s routers %v in the new file", x, now)
				}
			}
			if note := "# note of " + proto; !strings.Contains(p.text("other.yml"), note) {
				t.Errorf("%q did not move\n%s", note, p.text("other.yml"))
			}
		})
	}
}

func TestAnEditWithAnOldFileNameTouchesOneRoute(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		if p.agent != nil {
			t.Skip("the agent names its own files")
		}
		p.onlyFile("dynamic.yml", sameNames(true, "http", "tcp"))
		was := p.sections("dynamic.yml")
		p.code(p.save("gone::web", "http"), 200)
		p.othersStay("dynamic.yml", "http", was)
		p.code(p.save("gone::web", "http", "serviceName", "fresh"), 200)
		p.othersStay("dynamic.yml", "http", was)
		if now := p.names("dynamic.yml", "http", "routers"); !reflect.DeepEqual(now, []string{"fresh"}) {
			t.Errorf("routers %v", now)
		}
	})
}

func TestAMoveLeavesTheRoutesOfTheNewFile(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.write("other.yml", sameNames(true, "tcp", "udp"))
		was := p.sections("other.yml")
		p.code(p.save("dynamic.yml::web", "http", "configFile", "other.yml", "serviceName", "fresh", "originalProtocol", "http"), 200)
		p.othersStay("other.yml", "http", was)
	})
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.write("other.yml", sameNames(false, "http"))
		p.code(p.save("dynamic.yml::web", "http", "configFile", "other.yml", "serviceName", "fresh", "originalProtocol", "http"), 200)
		if now := p.names("other.yml", "http", "routers"); !reflect.DeepEqual(now, []string{"fresh", "web"}) {
			t.Errorf("routers %v", now)
		}
	})
}

func TestAChangeOfTypeMovesTheRoute(t *testing.T) {
	for _, file := range []string{"dynamic.yml", "other.yml"} {
		for _, name := range []string{"web", "fresh"} {
			t.Run(file+" as "+name, func(t *testing.T) {
				onBoth(t, func(t *testing.T, p *samePlace) {
					p.write("dynamic.yml", sameNames(false, "http", "udp"))
					was := p.sections("dynamic.yml")
					delete(was, "http")
					p.code(p.save("dynamic.yml::web", "tcp", "originalProtocol", "http", "configFile", file, "serviceName", name), 200)
					if s := p.section("dynamic.yml", "http"); len(s) != 0 {
						t.Errorf("the old route is still there: %v", s)
					}
					if now := p.names(file, "tcp", "routers"); !reflect.DeepEqual(now, []string{name}) {
						t.Errorf("tcp routers %v", now)
					}
					p.othersStay("dynamic.yml", "http", was)
				})
			})
		}
	}
}

func TestAChangeOfTypeTakesWhatTheRouteOwns(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		text := block("http", "web", "      middlewares: [web-headers]\n") +
			"  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n" +
			"tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: 'db:1'}]}}\n"
		p.write("dynamic.yml", strings.Replace(text, "      loadBalancer:\n", "      loadBalancer:\n        serversTransport: web-transport\n", 1))
		p.appendSettings(t, "managed_middlewares: {'"+p.prefix+"web-headers': {kind: route-headers, route: web}, '"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}}\n")
		db := fmt.Sprint(p.section("dynamic.yml", "tcp")["services"].(map[string]any)["web"])
		p.code(p.save("dynamic.yml::web", "tcp", "originalProtocol", "http"), 200)
		if s := p.section("dynamic.yml", "http"); len(s) != 0 {
			t.Errorf("left behind %v", s)
		}
		if now := fmt.Sprint(p.section("dynamic.yml", "tcp")["services"].(map[string]any)["web"]); now != db {
			t.Errorf("the service of another route changed: %s, was %s", now, db)
		}
		if b, _ := readSettings(p.settings); strings.Contains(string(b), "web-headers") || strings.Contains(string(b), "web-transport") {
			t.Errorf("ledger\n%s", b)
		}
	})
}

func TestAChangeOfTypeIsRefusedWhenTheNameIsTaken(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "http", "tcp"))
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "tcp", "originalProtocol", "http"), 409, before, "already exists")
		p.refused(p.save("dynamic.yml::web", "tcp", "originalProtocol", "http", "configFile", "other.yml"), 409, before, "already exists")
	})
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "tcp"))
		p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", "http")+"}\n")
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "http", "originalProtocol", "tcp"), 409, before, "already exists")
	})
}

func TestAnEditThatNamesNoRouteIsRefused(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "http", "tcp"))
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "udp"), 409, before, "route_type_needed", "HTTP, TCP", "originalProtocol")
		p.refused(p.save("dynamic.yml::web", "udp", "originalProtocol", "sctp"), 409, before, "route_type_needed")
		p.refused(p.save("dynamic.yml::web", "udp", "originalProtocol", "udp"), 404, before, "not found")
	})
}

func TestAnEditWithoutTheTypeStillWorksForOneRoute(t *testing.T) {
	for _, proto := range allTypes {
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.write("dynamic.yml", sameNames(false, proto))
			p.code(p.save("dynamic.yml::web", proto, "serviceName", "fresh"), 200)
			if now := p.names("dynamic.yml", proto, "routers"); !reflect.DeepEqual(now, []string{"fresh"}) {
				t.Errorf("routers %v", now)
			}
		})
	}
}

func TestAnEditBesideADisabledRoute(t *testing.T) {
	for _, pair := range [][2]string{{"http", "tcp"}, {"tcp", "http"}, {"udp", "tcp"}} {
		live, off := pair[0], pair[1]
		for i := range 2 {
			for _, more := range [][]string{nil, {"serviceName", "fresh"}, {"configFile", "other.yml"}} {
				t.Run(fmt.Sprint(live, " live ", i, more), func(t *testing.T) {
					onBoth(t, func(t *testing.T, p *samePlace) {
						p.write("dynamic.yml", sameNames(true, live))
						p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", off)+"}\n")
						p.code(p.save("dynamic.yml::web", live, append(slices.Clone(more), sentOrNot(live)[i]...)...), 200)
						if now := p.disabled(); !reflect.DeepEqual(now, map[string]string{"dynamic.yml::web": off}) {
							t.Errorf("disabled %v", now)
						}
						if !strings.Contains(p.text("dynamic.yml")+p.text("other.yml"), "10.0.0.9:99") {
							t.Errorf("not saved")
						}
					})
					onBoth(t, func(t *testing.T, p *samePlace) {
						p.write("dynamic.yml", sameNames(true, live))
						p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", off)+"}\n")
						was := p.sections("dynamic.yml")
						p.code(p.save("dynamic.yml::web", off, append(slices.Clone(more), sentOrNot(off)[i]...)...), 200)
						p.othersStay("dynamic.yml", off, was)
						now := p.disabled()
						if len(now) != 1 || !slices.Contains([]string{now["dynamic.yml::web"], now["dynamic.yml::fresh"], now["other.yml::web"]}, off) {
							t.Errorf("disabled %v", now)
						}
						if b, _ := readSettings(p.settings); !strings.Contains(string(b), "- new\n") {
							t.Errorf("not saved\n%s", b)
						}
					})
				})
			}
		}
	}
}

func TestADisabledRouteCanChangeItsType(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "udp"))
		p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", "http")+"}\n")
		before := p.text("dynamic.yml")
		p.code(p.save("dynamic.yml::web", "tcp", "originalProtocol", "http"), 200)
		if now := p.disabled(); !reflect.DeepEqual(now, map[string]string{"dynamic.yml::web": "tcp"}) {
			t.Errorf("disabled %v", now)
		}
		b, _ := readSettings(p.settings)
		if p.text("dynamic.yml") != before || !strings.Contains(string(b), "address: 10.0.0.9:99") || strings.Contains(string(b), "http://kept") {
			t.Errorf("file\n%s\nsettings\n%s", p.text("dynamic.yml"), b)
		}
		before = p.state()
		p.refused(p.save("dynamic.yml::web", "udp", "originalProtocol", "tcp"), 409, before, "already exists")
	})
}

func TestADisabledRouteDoesNotReplaceAnother(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", "tcp")+", "+p.saved("dynamic.yml::fresh", "http")+"}\n")
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "tcp", "serviceName", "fresh"), 409, before, "already exists")
	})
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", "http")+"}\n")
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "http"), 409, before, "already exists")
	})
}

func TestAMoveKeepsWhatAnotherRouteOwnsOrUses(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		http := strings.Replace(block("http", "web", "      middlewares: [web-headers]\n"), "      loadBalancer:\n", "      loadBalancer:\n        serversTransport: web-transport\n", 1) +
			"  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n"
		p.write("dynamic.yml", http+block("tcp", "web", ""))
		p.appendSettings(t, "managed_middlewares: {'"+p.prefix+"web-headers': {kind: route-headers, route: web}, '"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}}\n")
		was := p.sections("dynamic.yml")
		p.code(p.save("dynamic.yml::web", "tcp", "originalProtocol", "tcp", "configFile", "other.yml"), 200)
		p.othersStay("dynamic.yml", "tcp", was)
		if b, _ := readSettings(p.settings); !strings.Contains(string(b), "web-headers") || !strings.Contains(string(b), "web-transport") {
			t.Errorf("ledger\n%s", b)
		}
	})
	for _, more := range [][]string{{"configFile", "other.yml"}, {"configFile", "other.yml", "serviceName", "fresh"}, {"serviceName", "fresh"}} {
		t.Run(fmt.Sprint(more), func(t *testing.T) {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [web-headers]}\n    api: {rule: Host(`a`), service: api, middlewares: [web-headers]}\n"+
					"  services:\n    web: {loadBalancer: {serversTransport: web-transport, servers: [{url: 'http://w'}]}}\n    api: {loadBalancer: {serversTransport: web-transport, servers: [{url: 'http://a'}]}}\n"+
					"  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
				p.appendSettings(t, "managed_middlewares: {'"+p.prefix+"web-headers': {kind: route-headers, route: web}, '"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}}\n")
				p.code(p.save("dynamic.yml::web", "http", append([]string{"originalProtocol", "http", "headersPresetPresent", "true"}, more...)...), 200)
				if now := p.names("dynamic.yml", "http", "middlewares"); !reflect.DeepEqual(now, []string{"web-headers"}) {
					t.Errorf("middlewares %v", now)
				}
				if now := p.names("dynamic.yml", "http", "serversTransports"); !reflect.DeepEqual(now, []string{"web-transport"}) {
					t.Errorf("transports %v", now)
				}
			})
		})
	}
}

func TestADeleteKeepsTheTransportOfTheHTTPRoute(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		http := strings.Replace(block("http", "web", ""), "      loadBalancer:\n", "      loadBalancer:\n        serversTransport: web-transport\n", 1) +
			"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n"
		p.write("dynamic.yml", http+block("tcp", "web", ""))
		p.appendSettings(t, "managed_middlewares: {'"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}}\n")
		was := p.sections("dynamic.yml")
		form := url.Values{"protocol": {"tcp"}, "configFile": {"dynamic.yml"}}
		if p.agent != nil {
			form.Set("agent_id", "a1")
		}
		p.code(p.do("POST", "/delete/dynamic.yml::web", form.Encode(), formHeaders), 200)
		p.othersStay("dynamic.yml", "tcp", was)
	})
}

func TestAToggleTouchesOneRoute(t *testing.T) {
	eachTwin(t, func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any) {
		p.code(p.toggle("dynamic.yml::web", false, proto), 200)
		p.othersStay("dynamic.yml", proto, was)
		if s := p.section("dynamic.yml", proto); len(s) != 0 {
			t.Errorf("still live %v", s)
		}
		if now := p.disabled(); !reflect.DeepEqual(now, map[string]string{"dynamic.yml::web": proto}) {
			t.Fatalf("disabled %v", now)
		}
		before := p.state()
		p.refused(p.toggle("dynamic.yml::web", false, proto), 200, before)
		for other := range was {
			if other != proto {
				p.refused(p.toggle("dynamic.yml::web", false, other), 409, before, "was not switched off")
				p.refused(p.toggle("dynamic.yml::web", true, other), 200, before)
			}
		}
		p.code(p.toggle("dynamic.yml::web", true, proto), 200)
		if now := p.sections("dynamic.yml"); !reflect.DeepEqual(now, was) {
			t.Errorf("after switching it back on %v, was %v", now, was)
		}
		if now := p.disabled(); len(now) != 0 {
			t.Errorf("disabled %v", now)
		}
	})
}

func TestAToggleWithoutTheType(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "tcp", "udp"))
		before := p.state()
		p.refused(p.toggle("dynamic.yml::web", false, ""), 409, before, "route_type_needed", "TCP, UDP", "protocol")
		p.refused(p.toggle("dynamic.yml::web", false, "sctp"), 409, before, "route_type_needed")
		p.refused(p.toggle("dynamic.yml::web", false, "http"), 404, before, "not found")
		p.refused(p.toggle("dynamic.yml::web", true, "http"), 404, before, "not found")
		p.write("dynamic.yml", sameNames(false, "udp"))
		p.code(p.toggle("dynamic.yml::web", false, ""), 200)
		p.code(p.toggle("dynamic.yml::web", true, ""), 200)
		if now := p.names("dynamic.yml", "udp", "routers"); len(now) != 1 {
			t.Errorf("routers %v", now)
		}
	})
}

func (p *samePlace) rawGet(proto string) *httptest.ResponseRecorder {
	path := "/api/routes/dynamic.yml::web/raw"
	if proto != "" {
		path += "?protocol=" + proto
	}
	return p.do("GET", path, "", nil)
}

func (p *samePlace) rawSave(proto, content string) *httptest.ResponseRecorder {
	body := map[string]any{"content": content}
	if proto != "" {
		body["protocol"] = proto
	}
	b, _ := json.Marshal(body)
	return p.do("POST", "/api/routes/dynamic.yml::web/raw", string(b), nil)
}

func TestTheRawEditorTouchesOneRoute(t *testing.T) {
	eachTwin(t, func(t *testing.T, p *samePlace, proto string, was map[string]map[string]any) {
		if p.agent != nil {
			t.Skip("the agent has its own editor")
		}
		w := p.rawGet(proto)
		p.code(w, 200)
		var shown struct{ Raw, Proto string }
		json.Unmarshal(w.Body.Bytes(), &shown)
		if shown.Proto != proto || !strings.Contains(shown.Raw, "note of "+proto) && !strings.Contains(shown.Raw, proto+":") {
			t.Fatalf("shown %s\n%s", shown.Proto, shown.Raw)
		}
		edited := strings.ReplaceAll(shown.Raw, "10.0.0.1", "10.0.0.9")
		p.code(p.rawSave(proto, edited), 200)
		p.othersStay("dynamic.yml", proto, was)
		if !strings.Contains(fmt.Sprint(p.section("dynamic.yml", proto)), "10.0.0.9") {
			t.Errorf("not saved\n%s", p.text("dynamic.yml"))
		}
		renamed := strings.Replace(edited, "web:", "fresh:", 1)
		before := p.state()
		first := slices.IndexFunc(allTypes, func(x string) bool { return was[x] != nil })
		if allTypes[first] == proto {
			p.code(p.rawSave("", edited), 200)
			p.othersStay("dynamic.yml", proto, was)
			before = p.state()
		} else {
			p.refused(p.rawSave("", edited), 409, before, "raw_route_taken")
		}
		p.refused(p.rawSave("", renamed), 409, before, "route_type_needed", "protocol")
		p.code(p.rawSave(proto, renamed), 200)
		p.othersStay("dynamic.yml", proto, was)
		if now := p.names("dynamic.yml", proto, "routers"); !reflect.DeepEqual(now, []string{"fresh"}) {
			t.Errorf("routers %v", now)
		}
	})
}

func TestTheRawEditorWithoutTheType(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		if p.agent != nil {
			t.Skip("the agent has its own editor")
		}
		p.write("dynamic.yml", sameNames(false, "http", "udp"))
		before := p.state()
		p.refused(p.rawGet(""), 200, before, `"proto":"http"`)
		p.refused(p.rawGet("tcp"), 404, before, "not found")
		p.refused(p.rawSave("tcp", sameNames(false, "tcp")), 404, before, "not found")
		p.refused(p.rawSave("http", sameNames(false, "udp")), 409, before, "raw_route_taken")
		p.write("dynamic.yml", sameNames(false, "udp"))
		p.code(p.rawGet(""), 200)
	})
}
