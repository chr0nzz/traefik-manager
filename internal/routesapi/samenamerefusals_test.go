package routesapi

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (p *samePlace) backups() []string {
	entries, _ := os.ReadDir(filepath.Join(p.dir, "backups"))
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (p *samePlace) refusesAll(want int, send func() *httptest.ResponseRecorder, texts ...string) {
	p.t.Helper()
	before, kept := p.state(), p.backups()
	posts := 0
	if p.agent != nil {
		posts = len(p.agent.posts)
	}
	p.refused(send(), want, before, texts...)
	if now := p.backups(); !reflect.DeepEqual(now, kept) {
		p.t.Errorf("backups %v, were %v", now, kept)
	}
	if p.agent != nil && len(p.agent.posts) != posts {
		p.t.Errorf("written to the agent: %v", p.agent.posts[posts:])
	}
}

func (p *samePlace) removeWith(more ...string) *httptest.ResponseRecorder {
	form := url.Values{}
	for i := 0; i < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	if p.agent != nil {
		form.Set("agent_id", "a1")
	}
	return p.do("POST", "/delete/dynamic.yml::web", form.Encode(), formHeaders)
}

func TestADeleteWithoutTheTypeIsNotGuessed(t *testing.T) {
	for _, types := range [][]string{{"http", "tcp"}, {"tcp", "udp"}, allTypes} {
		for _, sent := range [][]string{{}, {"protocol", "sctp"}, {"enabled", "true"}, {"configFile", "dynamic.yml"}} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", sameNames(true, types...))
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.removeWith(sent...) }, "route_type_needed", strings.ToUpper(strings.Join(types, ", ")), "protocol")
				for _, x := range types {
					p.code(p.removeWith("protocol", x), 200)
				}
			})
		}
	}
}

func TestADisabledRouteOfAnotherTypeCountsToo(t *testing.T) {
	for _, pair := range [][2]string{{"http", "tcp"}, {"tcp", "http"}, {"udp", "tcp"}} {
		live, off := pair[0], pair[1]
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.write("dynamic.yml", sameNames(true, live))
			p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", off)+"}\n")
			p.refusesAll(409, func() *httptest.ResponseRecorder { return p.removeWith() }, "route_type_needed")
			p.code(p.removeWith("enabled", "true"), 200)
			if now := p.disabled(); len(p.names("dynamic.yml", live, "routers")) != 0 || !reflect.DeepEqual(now, map[string]string{"dynamic.yml::web": off}) {
				t.Errorf("disabled %v", now)
			}
			p.code(p.removeWith(), 200)
			if now := p.disabled(); len(now) != 0 {
				t.Errorf("disabled %v", now)
			}
		})
	}
}

func TestADeleteWithoutTheTypeStillWorksForOneType(t *testing.T) {
	for _, proto := range allTypes {
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.write("dynamic.yml", sameNames(true, proto))
			p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", proto)+"}\n")
			p.code(p.removeWith(), 200)
			if now := p.disabled(); len(p.names("dynamic.yml", proto, "routers")) != 0 || len(now) != 1 {
				t.Errorf("disabled %v", now)
			}
		})
	}
}

func TestAMoveOntoAnotherRouteIsRefused(t *testing.T) {
	for _, proto := range allTypes {
		for _, sent := range [][]string{{"originalProtocol", proto}, nil} {
			onBoth(t, func(t *testing.T, p *samePlace) {
				p.write("dynamic.yml", sameNames(true, proto))
				p.write("other.yml", sameNames(false, proto))
				move := append([]string{"configFile", "other.yml"}, sent...)
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.save("dynamic.yml::web", proto, move...) }, "A route named web already exists")
				p.code(p.save("dynamic.yml::web", proto, sent...), 200)
				p.code(p.save("dynamic.yml::web", proto, append(move, "serviceName", "fresh")...), 200)
				if now := p.names("other.yml", proto, "routers"); !reflect.DeepEqual(now, []string{"fresh", "web"}) {
					t.Errorf("routers %v", now)
				}
			})
		}
	}
}

func TestAMoveOntoADisabledRouteIsRefused(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.appendSettings(t, "disabled_routes: {"+p.saved("other.yml::web", "http")+"}\n")
		p.refusesAll(409, func() *httptest.ResponseRecorder {
			return p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml")
		}, "A route named web already exists")
	})
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.appendSettings(t, "disabled_routes: {"+p.saved("other.yml::web", "tcp")+"}\n")
		p.code(p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml"), 200)
	})
}

func TestASaveUnderTheIDOfARouteThatIsGoneDoesNotReplaceAnother(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", sameNames(true, "http"))
		p.refusesAll(409, func() *httptest.ResponseRecorder { return p.save("other.yml::web", "http") }, "A route named web already exists")
	})
}

func TestAMoveOntoAServiceInUseMakesNoBackup(t *testing.T) {
	onBoth(t, func(t *testing.T, p *samePlace) {
		p.write("dynamic.yml", "http:\n  routers:\n"+httpRoute("web", "web-service")+"  services:\n"+httpService("web-service", "mine", ""))
		p.write("other.yml", "http:\n  routers:\n"+httpRoute("api", "web-service")+"  services:\n"+httpService("web-service", "theirs", ""))
		p.refusesAll(409, func() *httptest.ResponseRecorder {
			return p.save("dynamic.yml::web", "http", "originalProtocol", "http", "configFile", "other.yml")
		}, "web-service")
	})
}

func TestSwitchingOffDoesNotReplaceASavedRoute(t *testing.T) {
	for _, proto := range allTypes {
		onBoth(t, func(t *testing.T, p *samePlace) {
			p.write("dynamic.yml", sameNames(true, proto))
			p.appendSettings(t, "disabled_routes: {"+p.saved("dynamic.yml::web", proto)+"}\n")
			for _, sent := range []string{proto, ""} {
				p.refusesAll(409, func() *httptest.ResponseRecorder { return p.toggle("dynamic.yml::web", false, sent) }, "web was not switched off")
			}
		})
	}
}
