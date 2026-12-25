package routes

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestTheNameOfADisabledRouteIsTaken(t *testing.T) {
	off := func(proto any, file any) yamlrt.Map {
		return yamlrt.Map{{Key: "protocol", Value: proto}, {Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "x"}}}, {Key: "configFile", Value: file}}
	}
	disabled := yamlrt.Map{{Key: "f0.yml::off", Value: off("http", "f0.yml")}, {Key: "plain", Value: off(nil, nil)}, {Key: "f0.yml::db", Value: off("tcp", "f0.yml")},
		{Key: "f0.yml::web", Value: off("http", "f0.yml")}, {Key: "agent_a1::f0.yml::far", Value: off("http", "f0.yml")}}
	src := "http:\n  routers:\n    web: {rule: a, service: s}\n  services:\n    s: {loadBalancer: {servers: []}}\n"
	for _, note := range []string{"", "# note\n"} {
		for name, file := range map[string]string{"off": "f0.yml", "plain": "manager.yml", "db": "", "far": "", "free": "", "web": ""} {
			b := newRawBox(t, note+src)
			b.env.Disabled = disabled
			view := b.get("web")
			for what, text := range map[string]string{"a new name": strings.Replace(view, "web:", name+":", 1), "one more route": strings.Replace(view, "    web:", "    "+name+": {rule: b, service: s}\n    web:", 1)} {
				if name == "web" && what == "one more route" {
					continue
				}
				res := RawSave(b.env, "web", RawSaveInput{Content: text})
				if file == "" {
					if !res.Writes() {
						t.Errorf("%s %q: refused: %+v", what, name, res.Reply)
					}
					continue
				}
				if res.Writes() || res.Reply.Code != "raw_route_taken" || res.Reply.Params["file"] != file {
					t.Errorf("%s %q: %+v", what, name, res.Reply)
				}
			}
		}
	}
}
