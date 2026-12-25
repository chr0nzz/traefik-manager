package routes

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const anchoredFile = "# top\nx: &l [a, b]\nhttp:\n  routers:\n    other: {rule: Host(`o`), service: other, middlewares: *l}\n  services:\n    other:   # why\n      loadBalancer: {servers: [{url: 'http://o'}]}\ntls:\n  options:\n    keep: {minVersion: VersionTLS12, cipherSuites: *l}\n"

func onlyAdded(t *testing.T, where, got string, sections map[string][]string) {
	t.Helper()
	now := values(t, got)
	if tops := keysOf(now); !slices.Equal(tops, []string{"http", "tls", "x"}) {
		t.Fatalf("%q: sections %v\n%s", where, tops, got)
	}
	for path, want := range sections {
		if have := keysOf(now, strings.Split(path, ".")...); !slices.Equal(have, want) {
			t.Fatalf("%q: %s %v\n%s", where, path, have, got)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(anchoredFile), "\n") {
		if !strings.Contains(got, line+"\n") {
			t.Fatalf("%q: line %q changed\n%s", where, line, got)
		}
	}
}

func TestHostileTextInServicesProfilesAndTheSelfRoute(t *testing.T) {
	saved := 0
	run := func(where string, sections map[string][]string, edit func(env *EditEnv) (*EditResult, error)) {
		env := editEnv(t, yamlrt.Map{})
		os.WriteFile(env.Raw.Paths[0], []byte(anchoredFile), 0o600)
		res, err := edit(env)
		switch {
		case err != nil:
			t.Errorf("%q: %v", where, err)
		case res.Status != 200 && res.Writes():
			t.Errorf("%q: refused and writes", where)
		case res.Status == 200 && len(res.writes) == 1:
			saved++
			onlyAdded(t, where, string(res.writes[0].data), sections)
		}
	}
	base := map[string][]string{"http": {"routers", "services"}, "http.routers": {"other"}, "tls": {"options"}, "tls.options": {"keep"}}
	with := func(path string, names ...string) map[string][]string {
		out := map[string][]string{}
		for k, v := range base {
			out[k] = v
		}
		out[path] = append(slices.Clone(names), base[path]...)
		slices.Sort(out[path])
		return out
	}
	for _, text := range hostile {
		body, _ := json.Marshal(map[string]any{"name": "fresh", "type": "loadBalancer", "children": []any{map[string]any{"address": text}},
			"healthCheck": map[string]any{"enabled": true, "path": text, "headers": map[string]any{text: text}}})
		run("service "+text, with("http.services", "fresh", "other"), func(env *EditEnv) (*EditResult, error) {
			return ServiceSave(env, ServiceSaveInput{Body: string(body), Fields: yamlrt.Map{{Key: "name", Value: "fresh"}}})
		})
		run("profile "+text, with("tls.options", "fresh"), func(env *EditEnv) (*EditResult, error) {
			return TLSOptionSave(env, TLSOptionInput{Body: yamlrt.Map{{Key: "name", Value: "fresh"}, {Key: "alpnProtocols", Value: []any{text}},
				{Key: "clientAuthType", Value: "RequireAnyClientCert"}, {Key: "clientAuthCAs", Value: []any{text}}}})
		})
		sections := with("http.routers", "tm")
		sections["http.services"] = []string{"other", "tm"}
		run("self route "+text, sections, func(env *EditEnv) (*EditResult, error) {
			return WriteSelfRouteInto(env, env.Raw.Paths[0], SelfRoute{Domain: text, ServiceURL: text, CertResolver: text, RouterName: "tm", EntryPoint: text})
		})
		run("self route name "+text, map[string][]string{"http": {"routers", "services"}, "tls.options": {"keep"}}, func(env *EditEnv) (*EditResult, error) {
			return WriteSelfRouteInto(env, env.Raw.Paths[0], SelfRoute{Domain: "d", ServiceURL: "u", RouterName: text})
		})
	}
	if saved < 3*len(hostile) {
		t.Errorf("only %d saves of %d", saved, 4*len(hostile))
	}
}
