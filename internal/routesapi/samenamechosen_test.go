package routesapi

import (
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

func (p *samePlace) drop(id string, more ...string) *httptest.ResponseRecorder {
	form := url.Values{}
	for i := 0; i < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	if p.agent != nil {
		form.Set("agent_id", "a1")
	}
	return p.do("POST", "/delete/"+id, form.Encode(), formHeaders)
}

func (p *samePlace) onlyFile(name, text string) {
	if p.agent != nil {
		p.agent.names, p.agent.files = []string{name}, map[string]string{name: text}
		return
	}
	p.env["CONFIG_PATHS"] = filepath.Join(p.dir, name)
	p.write(name, text)
}

func (p *samePlace) keep(rows ...string) {
	p.appendSettings(p.t, "disabled_routes: {"+strings.Join(rows, ", ")+"}\n")
}

func (p *samePlace) keys() []string {
	b, _ := readSettings(p.settings)
	var s struct {
		Disabled map[string]any `yaml:"disabled_routes"`
	}
	yaml.Unmarshal(b, &s)
	out := []string{}
	for k := range s.Disabled {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func storedAs(key, proto string) string {
	return "'" + key + "': {protocol: " + proto + ", router: {rule: x, service: k}, service: {loadBalancer: {servers: [{url: 'http://k'}]}}, configFile: dynamic.yml}"
}

func TestASaveFromAFileThatIsGoneReplacesNothing(t *testing.T) {
	for _, proto := range allTypes {
		for _, sent := range [][]string{{"originalProtocol", proto}, nil} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("other.yml", sameNames(false, proto))
				want, text := 409, "A route named web already exists"
				if sent != nil {
					want, text = 404, "not found"
				}
				for _, id := range []string{"gone.yml::web", "gone::web"} {
					p.refusesAll(want, func() *httptest.ResponseRecorder {
						return p.save(id, proto, append([]string{"configFile", "other.yml"}, sent...)...)
					}, text)
				}
			})
		}
	}
}

func TestASaveFromAFileThatIsGoneStillWorksForAFreeName(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("other.yml", sameNames(false, "tcp"))
		p.code(p.save("gone.yml::web", "http", "configFile", "other.yml"), 200)
		if p.names("other.yml", "http", "routers")[0] != "web" || p.names("other.yml", "tcp", "routers")[0] != "web" {
			t.Error(p.text("other.yml"))
		}
	})
}

func TestTheOneFileMayHaveANewName(t *testing.T) {
	for _, sent := range [][]string{{"originalProtocol", "http"}, nil} {
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.onlyFile("main.yml", sameNames(true, "http", "tcp"))
			tcp := p.section("main.yml", "tcp")
			p.code(p.save("dynamic.yml::web", "http", append([]string{"configFile", "main.yml"}, sent...)...), 200)
			if !strings.Contains(p.text("main.yml"), "10.0.0.9:99") || !reflect.DeepEqual(p.section("main.yml", "tcp"), tcp) {
				t.Error(p.text("main.yml"))
			}
			if now := p.names("main.yml", "http", "routers"); !reflect.DeepEqual(now, []string{"web"}) {
				t.Errorf("routers %v", now)
			}
		})
	}
}

func TestAFileTheAgentCannotReadIsNotAnOldName(t *testing.T) {
	for _, proto := range []string{"http", "tcp"} {
		for _, sent := range [][]string{{"originalProtocol", proto}, nil} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				if p.agent == nil {
					t.Skip("only an agent lists such files")
				}
				p.onlyFile("other.yml", sameNames(false, proto))
				p.agent.unreadable = []any{map[string]any{"name": "locked.yml", "code": "file_unreadable", "error": "no", "params": map[string]any{"file": "locked.yml", "detail": "no"}}}
				p.refusesAll(409, func() *httptest.ResponseRecorder {
					return p.save("locked.yml::web", proto, append([]string{"configFile", "other.yml"}, sent...)...)
				}, "locked.yml")
				p.refusesAll(409, func() *httptest.ResponseRecorder {
					return p.save("other.yml::web", proto, append([]string{"configFile", "locked.yml"}, sent...)...)
				}, "locked.yml")
				want := 409
				if sent != nil {
					want = 404
				}
				p.refusesAll(want, func() *httptest.ResponseRecorder {
					return p.save("gone.yml::web", proto, append([]string{"configFile", "other.yml"}, sent...)...)
				})
			})
		}
	}
}

func TestNoRefusedSaveMakesABackup(t *testing.T) {
	two := "http:\n  routers:\n" + httpRoute("web", "web-service") + httpRoute("api", "api-service") + "  services:\n" +
		httpService("web-service", "mine", "") + httpService("api-service", "theirs", "") + "  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n" +
		block("tcp", "web-tcp", "")
	for name, sent := range map[string][]string{
		"rename":         {"originalProtocol", "http", "serviceName", "api"},
		"rename untyped": {"serviceName", "api"},
		"headers":        {"originalProtocol", "http", "headersPresetPresent", "true", "headersPresetEnabled", "true"},
		"service":        {"originalProtocol", "http", "serviceRef", "nobody"},
		"server name":    {"originalProtocol", "http", "backendServerName", "a b"},
		"no backend":     {"originalProtocol", "http", "targetIp", ""},
		"no name":        {"serviceName", ""},
		"failover":       {"originalProtocol", "http", "backendsJsonHttp", `{"compositeType":"failover","children":[{"address":"a:1"},{"address":"b:1"},{"address":"c:1"}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", two)
				before, kept := p.state(), p.backups()
				w := p.save("dynamic.yml::web", "http", sent...)
				if w.Code != 400 && w.Code != 409 {
					t.Fatalf("answer %d: %s", w.Code, w.Body)
				}
				if p.state() != before || !reflect.DeepEqual(p.backups(), kept) {
					t.Errorf("backups %v, were %v", p.backups(), kept)
				}
			})
		})
	}
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", two)
		p.refusesAll(409, func() *httptest.ResponseRecorder {
			return p.save("dynamic.yml::web", "tcp", "originalProtocol", "http")
		}, "A route named web already exists")
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http"), 200)
		if p.agent == nil && len(p.backups()) != 1 {
			t.Errorf("backups %v", p.backups())
		}
	})
}

func TestAConfigFileNamedLikeAnAgentIsAFile(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		if p.agent != nil {
			t.Skip("a file of the host")
		}
		p.env["CONFIG_PATHS"] = p.cfg + "," + filepath.Join(p.dir, "agent_x.yml")
		p.write("agent_x.yml", sameNames(true, "http"))
		p.keep(storedAs("agent_x.yml::web", "tcp"))
		for _, sent := range [][]string{{"configFile", "agent_x.yml"}, nil} {
			for _, id := range []string{"agent_x.yml::web", "web"} {
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.drop(id, sent...) }, "route_type_needed", "HTTP, TCP")
			}
		}
		p.code(p.drop("web", "configFile", "agent_x.yml", "enabled", "false"), 200)
		if now := p.keys(); len(now) != 0 || len(p.names("agent_x.yml", "http", "routers")) != 1 {
			t.Errorf("stored %v", now)
		}
	})
}

func TestAStoredRouteWithAnUnknownTypeCounts(t *testing.T) {
	for _, odd := range []string{"sctp", "HTTP", "5", "null", "[tcp]"} {
		t.Run(odd, func(t *testing.T) {
			onBoth(t, func(t *testing.T, p *samePlace) {
				key := p.prefix + "dynamic.yml::web"
				p.write("dynamic.yml", sameNames(true, "tcp"))
				p.keep(storedAs(key, odd))
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.removeWith("configFile", "dynamic.yml") }, "route_type_needed")
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.removeWith() }, "route_type_needed")
				p.code(p.removeWith("configFile", "dynamic.yml", "protocol", "tcp"), 200)
				if now := p.keys(); !reflect.DeepEqual(now, []string{key}) || len(p.names("dynamic.yml", "tcp", "routers")) != 0 {
					t.Fatalf("stored %v", now)
				}
				p.code(p.removeWith("configFile", "dynamic.yml"), 200)
				if now := p.keys(); len(now) != 0 {
					t.Errorf("stored %v", now)
				}
			})
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", sameNames(true, "tcp"))
				p.keep(storedAs(p.prefix+"dynamic.yml::web", odd))
				p.code(p.removeWith("configFile", "dynamic.yml", "enabled", "false"), 200)
				if now := p.keys(); len(now) != 0 || len(p.names("dynamic.yml", "tcp", "routers")) != 1 {
					t.Errorf("stored %v", now)
				}
			})
		})
	}
}

func TestADeleteStaysInTheChosenFile(t *testing.T) {
	for _, sent := range [][]string{nil, {"configFile", "other.yml"}, {"protocol", "http"}, {"enabled", "false"}, {"enabled", "true"},
		{"configFile", "other.yml", "protocol", "http"}, {"configFile", "other.yml", "enabled", "false", "protocol", "http"}} {
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.keep(storedAs(p.prefix+"dynamic.yml::web", "http"))
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("other.yml::web", sent...) })
			if len(sent) > 0 && sent[0] == "configFile" {
				p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("web", sent...) })
			}
			p.write("dynamic.yml", sameNames(true, "http"))
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("other.yml::web", sent...) })
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("gone.yml::web", sent[:0]...) })
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("gone.yml::web", "configFile", "gone.yml") })
		})
	}
}

func TestADeleteStaysOnTheChosenServer(t *testing.T) {
	for _, sent := range [][]string{nil, {"protocol", "http"}, {"enabled", "false"}, {"configFile", "dynamic.yml"}} {
		for _, id := range []string{"web", "dynamic.yml::web"} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				rows := []string{storedAs("agent_a2::web", "http"), storedAs("agent_a2::dynamic.yml::web", "http")}
				if p.agent == nil {
					rows = append(rows, storedAs("agent_a1::web", "http"), storedAs("agent_a1::dynamic.yml::web", "http"))
				} else {
					rows = append(rows, storedAs("web", "http"), storedAs("dynamic.yml::web", "http"))
				}
				p.keep(rows...)
				p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop(id, sent...) })
			})
		}
	}
}

func TestTheKeyOfAnotherServerOnlyWorksWhenThatServerIsGone(t *testing.T) {
	for _, sent := range [][]string{nil, {"enabled", "false"}, {"protocol", "http"}, {"configFile", "dynamic.yml"}} {
		onBoth(t, func(t *testing.T, p *samePlace) {
			if p.agent != nil {
				t.Skip("an agent only sees its own keys")
			}
			p.keep(storedAs("agent_a1::web", "http"), storedAs("agent_left::web", "http"))
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("agent_a1::web", sent...) })
			paths := p.env["CONFIG_PATHS"]
			p.onlyFile("dynamic.yml", sameNames(true, "http"))
			p.refusesAll(404, func() *httptest.ResponseRecorder { return p.drop("agent_a1::web", sent...) })
			p.env["CONFIG_PATHS"] = paths
			p.code(p.drop("agent_left::web", sent...), 200)
			if now := p.keys(); !reflect.DeepEqual(now, []string{"agent_a1::web"}) {
				t.Errorf("stored %v", now)
			}
		})
	}
}

func TestEveryStoredRouteCanBeRemoved(t *testing.T) {
	for _, id := range []string{"web", "dynamic.yml::web", "gone.yml::web", "agent_x.yml::web", "agent_web"} {
		for _, sent := range [][]string{nil, {"configFile", "dynamic.yml"}, {"enabled", "false"}, {"protocol", "http"}} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.keep(storedAs(p.prefix+id, "http"))
				p.code(p.drop(id, sent...), 200)
				if now := p.keys(); len(now) != 0 {
					t.Errorf("stored %v", now)
				}
				if _, err := os.Stat(filepath.Join(p.dir, "backups")); err == nil && len(p.backups()) > 0 {
					t.Errorf("backups %v", p.backups())
				}
			})
		}
	}
}
