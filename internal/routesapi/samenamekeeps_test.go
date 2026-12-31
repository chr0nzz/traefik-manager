package routesapi

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func httpRoute(name, service string) string {
	return "    " + name + ": {rule: Host(`" + name + "`), service: " + service + "}\n"
}

func httpService(name, host, transport string) string {
	link := ""
	if transport != "" {
		link = "serversTransport: " + transport + ", "
	}
	return "    " + name + ": {loadBalancer: {" + link + "servers: [{url: 'http://" + host + ":1'}]}}\n"
}

func tcpRoute(name, service string) string {
	return "    " + name + ": {rule: HostSNI(`*`), service: " + service + "}\n"
}

func tcpService(name, host, transport string) string {
	link := ""
	if transport != "" {
		link = "serversTransport: " + transport + ", "
	}
	return "    " + name + ": {loadBalancer: {" + link + "servers: [{address: '" + host + ":1'}]}}\n"
}

func (p *samePlace) owns(keys ...string) {
	rows := ""
	for _, k := range keys {
		rows += "'" + p.prefix + k + "': {kind: route-transport, route: web}, "
	}
	p.appendSettings(p.t, "managed_middlewares: {"+rows+"}\n")
}

func (p *samePlace) remove(proto string) *httptest.ResponseRecorder {
	form := url.Values{"protocol": {proto}, "configFile": {"dynamic.yml"}, "enabled": {"true"}}
	if p.agent != nil {
		form.Set("agent_id", "a1")
	}
	return p.do("POST", "/delete/dynamic.yml::web", form.Encode(), formHeaders)
}

func TestAnEditOfARouteThatIsGoneCleansNothing(t *testing.T) {
	for _, types := range [][]string{{"http", "tcp"}, {"tcp", "udp"}, allTypes} {
		for _, id := range []string{"other.yml::web", "gone.yml::web"} {
			for _, name := range []string{"web", "fresh"} {
				t.Run(fmt.Sprint(types, " ", id, " ", name), func(t *testing.T) {
					onBoth(t, func(t *testing.T, p *samePlace) {
						p.write("dynamic.yml", sameNames(true, types...))
						was := p.sections("dynamic.yml")
						if id == "gone.yml::web" || name == "web" {
							want, text := 409, "already exists"
							if id == "gone.yml::web" {
								want, text = 404, "not found"
							}
							p.refused(p.save(id, types[0], "serviceName", name), want, p.state(), text)
							return
						}
						p.code(p.save(id, types[0], "serviceName", name), 200)
						p.othersStay("dynamic.yml", types[0], was)
						if now := p.names("dynamic.yml", types[0], "routers"); !slices.Contains(now, name) {
							t.Errorf("routers %v", now)
						}
					})
				})
			}
		}
	}
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.write("other.yml", "")
		was := p.section("dynamic.yml", "http")["services"]
		p.code(p.save("other.yml::web", "http", "serviceName", "fresh"), 200)
		if now := p.section("dynamic.yml", "http")["services"].(map[string]any); !reflect.DeepEqual(now["web-http"], was.(map[string]any)["web-http"]) {
			t.Errorf("services %v", now)
		}
	})
}

func TestATransportUsedInAnotherFileStays(t *testing.T) {
	for _, proto := range []string{"http", "tcp"} {
		other := map[string]string{"http": "tcp", "tcp": "http"}[proto]
		key := map[string]string{"http": "tp::web-transport", "tcp": "tcptp::web-transport"}[proto]
		for name, change := range map[string]func(p *samePlace) *httptest.ResponseRecorder{
			"delete": func(p *samePlace) *httptest.ResponseRecorder { return p.remove(proto) },
			"type change": func(p *samePlace) *httptest.ResponseRecorder {
				return p.save("dynamic.yml::web", other, "originalProtocol", proto)
			},
			"type change and move": func(p *samePlace) *httptest.ResponseRecorder {
				return p.save("dynamic.yml::web", other, "originalProtocol", proto, "configFile", "other.yml")
			},
			"move": func(p *samePlace) *httptest.ResponseRecorder {
				return p.save("dynamic.yml::web", proto, "originalProtocol", proto, "configFile", "other.yml", "serviceName", "fresh")
			},
			"save without transport settings": func(p *samePlace) *httptest.ResponseRecorder {
				return p.save("dynamic.yml::web", proto, "originalProtocol", proto, "tcpDialTimeout", "")
			},
			"another service": func(p *samePlace) *httptest.ResponseRecorder {
				return p.save("dynamic.yml::web", proto, "originalProtocol", proto, "serviceRef", "api")
			},
		} {
			for _, used := range []bool{true, false} {
				t.Run(fmt.Sprint(proto, " ", name, " used ", used), func(t *testing.T) {
					onBoth(t, func(t *testing.T, p *samePlace) {
						link := ""
						if used {
							link = "web-transport"
						}
						if proto == "http" {
							p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web")+"  services:\n"+httpService("web", "mine", "web-transport")+
								"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
							p.write("other.yml", "http:\n  routers:\n"+httpRoute("api", "api")+"  services:\n"+httpService("api", "theirs", link))
						} else {
							p.write("dynamic.yml", "tcp:\n  routers:\n"+tcpRoute("web", "web")+"  services:\n"+tcpService("web", "mine", "web-transport")+
								"  serversTransports:\n    web-transport: {dialTimeout: 3s}\n")
							p.write("other.yml", "tcp:\n  routers:\n"+tcpRoute("api", "api")+"  services:\n"+tcpService("api", "theirs", link))
						}
						p.owns(key)
						p.code(change(p), 200)
						want := []string{}
						if used {
							want = []string{"web-transport"}
						}
						if now := p.names("dynamic.yml", proto, "serversTransports"); !reflect.DeepEqual(now, want) {
							t.Errorf("transports %v, want %v\n%s", now, want, p.text("dynamic.yml"))
						}
					})
				})
			}
		}
	}
}

func TestATransportAnotherServiceUsesStaysOnASave(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web")+httpRoute("api", "api")+"  services:\n"+httpService("web", "mine", "web-transport")+
			httpService("api", "theirs", "web-transport")+"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
		p.owns("tp::web-transport")
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		if now := p.names("dynamic.yml", "http", "serversTransports"); !reflect.DeepEqual(now, []string{"web-transport"}) {
			t.Errorf("transports %v", now)
		}
		if b, _ := readSettings(p.settings); !strings.Contains(string(b), "tp::web-transport") {
			t.Error("the ledger row is gone")
		}
	})
}

func TestTheBackendsOfAWeightedRouteAreItsOwn(t *testing.T) {
	for _, used := range []bool{false, true} {
		onBoth(t, func(t *testing.T, p *samePlace) {
			link := ""
			if used {
				link = "web-transport"
			}
			p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web-service")+httpRoute("api", "api")+
				"  services:\n    web-service: {weighted: {services: [{name: web-backend-1, weight: 1}, {name: web-backend-2, weight: 1}]}}\n"+
				httpService("web-backend-1", "one", "web-transport")+httpService("web-backend-2", "two", "web-transport")+httpService("api", "theirs", link)+
				"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
			child := "{kind: composite-service, type: loadBalancer, child: true, parent: web-service, file: dynamic.yml}"
			p.appendSettings(t, "managed_middlewares: {'"+p.prefix+"tp::web-transport': {kind: route-transport, route: web}, '"+p.prefix+
				"svc::web-service': {kind: composite-service, type: weighted, children: [web-backend-1, web-backend-2], file: dynamic.yml}, '"+
				p.prefix+"svc::web-backend-1': "+child+", '"+p.prefix+"svc::web-backend-2': "+child+"}\n")
			p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "backendsJsonHttp",
				`{"compositeType": "weighted", "children": [{"kind": "manual", "address": "one:1", "weight": 1}, {"kind": "manual", "address": "two:1", "weight": 1}]}`), 200)
			if now := p.names("dynamic.yml", "http", "serversTransports"); (len(now) == 1) != used {
				t.Errorf("used %v: transports %v", used, now)
			}
		})
	}
}

func TestAMoveDoesNotOverwriteAService(t *testing.T) {
	for _, name := range []string{"web", "fresh"} {
		t.Run(name, func(t *testing.T) {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web-service")+"  services:\n"+httpService("web-service", "mine", ""))
				p.write("other.yml", "http:\n  routers:\n"+httpRoute("api", "web-service")+"  services:\n"+httpService("web-service", "theirs", ""))
				before := p.state()
				p.refused(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml", "serviceName", name), 409, before, "web-service", "already exists")
				p.refused(p.save("dynamic.yml::web", "http", "configFile", "other.yml", "serviceName", name), 409, before, "web-service")
			})
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("other.yml", "http:\n  routers:\n"+httpRoute("api", "kept-http")+"  services:\n"+httpService("kept-http", "theirs", ""))
				p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", "http")+"}\n")
				before := p.state()
				p.refused(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml", "serviceName", name), 409, before, "kept-http")
			})
		})
	}
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "http"))
		p.write("other.yml", "tcp:\n  routers:\n"+tcpRoute("api", "web")+"  services:\n"+tcpService("web", "theirs", ""))
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml"), 200)
	})
}

func TestAnOldClientThatChangesTheTypeKeepsAServiceInUse(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "shared")+"  services:\n"+httpService("shared", "mine", ""))
		p.write("other.yml", "http:\n  routers:\n"+httpRoute("api", "shared"))
		p.code(p.save("dynamic.yml::web", "tcp", "configFile", "other.yml"), 200)
		if now := p.names("dynamic.yml", "http", "services"); !reflect.DeepEqual(now, []string{"shared"}) {
			t.Errorf("services %v", now)
		}
	})
}

func TestAnOldClientThatMovesAndChangesTheTypeKeepsTheRoutesThere(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "http"))
		p.write("other.yml", sameNames(true, "http"))
		was := p.sections("other.yml")
		p.code(p.save("dynamic.yml::web", "udp", "configFile", "other.yml"), 200)
		p.othersStay("other.yml", "udp", was)
	})
}

func TestAnOldClientThatChangesTheTypeDoesNotTakeAService(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("api", "web")+"  services:\n"+httpService("web", "theirs", "")+sameNames(false, "tcp"))
		before := p.state()
		p.refused(p.save("dynamic.yml::web", "http"), 409, before, "already exists")
	})
}

func TestAHeadersMiddlewareAnotherRouteUsesStaysOnASave(t *testing.T) {
	for _, file := range []string{"dynamic.yml", "other.yml"} {
		for _, used := range []bool{true, false} {
			t.Run(fmt.Sprint(file, " ", used), func(t *testing.T) {
				onBoth(t, func(t *testing.T, p *samePlace) {
					web := "    web: {rule: Host(`w`), service: web, middlewares: [web-headers]}\n"
					api := httpRoute("api", "api")
					if used {
						api = "    api: {rule: Host(`a`), service: api, middlewares: [web-headers]}\n"
					}
					own := "  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n"
					if file == "dynamic.yml" {
						p.write("dynamic.yml", "http:\n  routers:\n"+web+api+"  services:\n"+httpService("web", "w", "")+httpService("api", "a", "")+own)
					} else {
						p.write("dynamic.yml", "http:\n  routers:\n"+web+"  services:\n"+httpService("web", "w", "")+own)
						p.write("other.yml", "http:\n  routers:\n"+api+"  services:\n"+httpService("api", "a", ""))
					}
					p.owns("web-headers")
					p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "headersPresetPresent", "true"), 200)
					if now := p.names("dynamic.yml", "http", "middlewares"); (len(now) == 1) != used {
						t.Errorf("middlewares %v", now)
					}
					if router := fmt.Sprint(p.section("dynamic.yml", "http")["routers"].(map[string]any)["web"]); strings.Contains(router, "web-headers") {
						t.Errorf("the route still has the headers: %s", router)
					}
				})
			})
		}
	}
}

func TestABackendEditIsSaved(t *testing.T) {
	for _, off := range allTypes {
		for _, on := range allTypes {
			if on == off {
				continue
			}
			t.Run(off+" off "+on+" edited", func(t *testing.T) {
				onBoth(t, func(t *testing.T, p *samePlace) {
					p.write("dynamic.yml", sameNames(false, off, on))
					p.code(p.toggle("dynamic.yml::web", false, off), 200)
					p.code(p.save("dynamic.yml::web", on, "originalProtocol", on), 200)
					if now := fmt.Sprint(p.section("dynamic.yml", on)); !strings.Contains(now, "10.0.0.9:99") {
						t.Errorf("the backend was not saved: %s", now)
					}
				})
			})
		}
		for _, sent := range [][]string{{"originalProtocol", off}, nil} {
			t.Run(fmt.Sprint(off, " switched off and edited ", sent), func(t *testing.T) {
				onBoth(t, func(t *testing.T, p *samePlace) {
					p.write("dynamic.yml", sameNames(false, off))
					p.code(p.toggle("dynamic.yml::web", false, off), 200)
					p.code(p.save("dynamic.yml::web", off, sent...), 200)
					b, _ := readSettings(p.settings)
					if !strings.Contains(string(b), "10.0.0.9:99") || strings.Contains(string(b), "10.0.0.1") {
						t.Errorf("the backend was not saved")
					}
					p.code(p.toggle("dynamic.yml::web", true, off), 200)
					if now := fmt.Sprint(p.section("dynamic.yml", off)); !strings.Contains(now, "10.0.0.9:99") {
						t.Errorf("after switching it on: %s", now)
					}
				})
			})
		}
	}
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "both")+httpRoute("api", "both")+"  services:\n"+httpService("both", "theirs", ""))
		p.code(p.toggle("dynamic.yml::api", false, "http"), 200)
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		if now := fmt.Sprint(p.section("dynamic.yml", "http")["services"]); !strings.Contains(now, "theirs") {
			t.Errorf("the service of a disabled route changed: %s", now)
		}
	})
}

func TestADeleteKeepsTheServiceOfItsDisabledTwinOnAnAgent(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		if p.agent == nil {
			t.Skip("the host keeps a copy, as version 1 does")
		}
		p.write("dynamic.yml", sameNames(false, "http"))
		p.appendSettings(t, "disabled_routes: {'agent_a1::dynamic.yml::web': {protocol: http, router: {rule: x, service: web}, service: {}, configFile: dynamic.yml}}\n")
		p.code(p.remove("http"), 200)
		if now := p.names("dynamic.yml", "http", "services"); !reflect.DeepEqual(now, []string{"web"}) {
			t.Errorf("services %v", now)
		}
	})
}

func TestTheDisabledRoutesOfAnotherServerDoNotCount(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(false, "http"))
		stranger := "agent_b2::dynamic.yml::api"
		if p.agent != nil {
			stranger = "dynamic.yml::api"
		}
		p.appendSettings(t, "disabled_routes: {'"+stranger+"': {protocol: http, router: {rule: x, service: web}, service: {}, configFile: dynamic.yml}}\n")
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		if now := fmt.Sprint(p.section("dynamic.yml", "http")); !strings.Contains(now, "10.0.0.9:99") {
			t.Errorf("the backend was not saved: %s", now)
		}
	})
}

func TestTheSecondNameOfAFileIsNotAnotherUser(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		if p.agent != nil {
			t.Skip("only the host has links")
		}
		link := filepath.Join(p.dir, "link.yml")
		if err := os.Symlink(p.cfg, link); err != nil {
			t.Fatal(err)
		}
		p.env["CONFIG_PATHS"] = p.cfg + "," + link
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web")+"  services:\n"+httpService("web", "mine", "web-transport")+
			"  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
		p.owns("tp::web-transport")
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		if now := p.names("dynamic.yml", "http", "serversTransports"); len(now) != 0 {
			t.Errorf("transports %v", now)
		}
	})
}
