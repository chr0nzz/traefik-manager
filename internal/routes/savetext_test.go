package routes

import (
	"encoding/json"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func saveSettings() yamlrt.Map {
	return yamlrt.Map{{Key: "domains", Value: []any{"example.com"}}, {Key: "cert_resolver", Value: "le"}}
}

const commentedFile = "# top\nhttp:\n  routers:\n    # keep me\n    other: &o\n      rule: Host(`o`)   # why\n      service: other\n    same: *o\n  services:\n    other:\n      loadBalancer: {servers: [{url: 'http://o'}]}\n"

var hostile = []string{"a\nb", "a\n    evil: {rule: x}", "a\r\n  x: y", "a\u0085b: c", "a\u2028b", "x: y", "x #y", "# x", "'x", "\"x", "'x: \"y", "&a x", "*o", "!!int 5", "{a: b}", "[a, b]",
	"- x", "? x", "| x", "> x", "%x", "@x", "`x`", "x:", ": x", "---", "...", "<<", "true", "12", "null", "~", "__TM_TEMPLATE_0__", "__TM_TPL_x__", "__TM_USER_0__", "{{ env \"A\" }}", "a {{ .b }}: c", "{{ a\n  evil: x }}", "\\n", "a\tb"}

func values(t *testing.T, text string) yamlrt.Map {
	t.Helper()
	hider := yamlrt.NewTextHider()
	c, err := ownfile.ParseConfig(hider.Hide(text), 1<<20)
	if err != nil {
		t.Fatalf("%v in\n%s", err, text)
	}
	m, _ := shownAll(c.Value, hider).(yamlrt.Map)
	return m
}

func shownAll(v any, h *yamlrt.TextHider) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := yamlrt.Map{}
		for _, it := range x {
			out = append(out, yamlrt.Item{Key: h.Show(it.Key), Value: shownAll(it.Value, h)})
		}
		return out
	case []any:
		out := []any{}
		for _, e := range x {
			out = append(out, shownAll(e, h))
		}
		return out
	case string:
		return h.Show(x)
	}
	return v
}

func keysOf(m yamlrt.Map, path ...string) []string {
	for _, k := range path {
		v, _ := m.Get(k)
		m, _ = v.(yamlrt.Map)
	}
	out := []string{}
	for _, it := range m {
		out = append(out, it.Key)
	}
	slices.Sort(out)
	return out
}

func holds(v any, want string) bool {
	switch x := v.(type) {
	case yamlrt.Map:
		return slices.ContainsFunc(x, func(it yamlrt.Item) bool { return strings.Contains(it.Key, want) || holds(it.Value, want) })
	case []any:
		return slices.ContainsFunc(x, func(e any) bool { return holds(e, want) })
	case string:
		return strings.Contains(x, want)
	}
	return false
}

func TestHostileFormTextStaysAValue(t *testing.T) {
	base := map[string]url.Values{
		"http": {"serviceName": {"web"}, "protocol": {"http"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}},
		"tcp":  {"serviceName": {"web"}, "protocol": {"tcp"}, "targetIp": {"", "10.0.0.1"}, "targetPort": {"", "80"}, "useTls": {"true"}},
		"udp":  {"serviceName": {"web"}, "protocol": {"udp"}, "targetIp": {"", "", "10.0.0.1"}, "targetPort": {"", "", "80"}},
	}
	fields := map[string][]string{
		"http": {"targetIp", "targetPort", "scheme", "httpRule", "subdomain", "domains", "middlewares", "entryPoints", "certResolver", "tlsWildcardMain", "tlsWildcardSans",
			"tlsOptionsProfile", "backendServerName", "peerCertSans", "serviceRef", "hp_referrer", "backend", "header", "child"},
		"tcp": {"tcpRule", "subdomain", "middlewaresTcp", "tcpBackendServerName", "tcpPeerCertSans", "backend"},
		"udp": {"udpEntryPoint", "backend"},
	}
	saved := 0
	for _, src := range []string{"", commentedFile} {
		for proto, list := range fields {
			for _, field := range list {
				for _, text := range hostile {
					form := url.Values{}
					for k, v := range base[proto] {
						form[k] = slices.Clone(v)
					}
					js := func(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }
					name := map[string]string{"http": "backendsJsonHttp", "tcp": "backendsJsonTcp", "udp": "backendsJsonUdp"}[proto]
					switch field {
					case "backend":
						form.Set(name, js(map[string]any{"servers": []any{map[string]any{"host": text, "port": "80"}}}))
					case "header":
						form.Set(name, js(map[string]any{"servers": []any{map[string]any{"host": "h"}}, "healthCheck": map[string]any{"enabled": true, "path": text, "headers": map[string]any{text: text}}}))
					case "child":
						form.Set(name, js(map[string]any{"children": []any{map[string]any{"kind": "service", "name": text}, map[string]any{"address": text}}}))
					case "hp_referrer":
						form.Set("headersPresetPresent", "true")
						form.Set("headersPresetEnabled", "true")
						form.Set(field, text)
					case "tcpBackendServerName", "tcpPeerCertSans":
						form.Set("tcpBackendTls", "true")
						form.Set(field, text)
					case "certResolver":
						form[field] = []string{text, text}
					default:
						form.Set(field, text)
					}
					env := editEnv(t, yamlrt.Map{})
					if src != "" {
						os.WriteFile(env.Raw.Paths[0], []byte(src), 0o600)
					}
					res, err := Save(env, SaveInput{Form: form, Settings: saveSettings()})
					where := proto + " " + field + " " + text
					if err != nil {
						if field != "scheme" {
							t.Errorf("%q: %v", where, err)
						}
						continue
					}
					if res.Status != 200 {
						if len(res.writes) != 0 || res.SaveLedger || res.SaveDisabled {
							t.Errorf("%q: refused and writes", where)
						}
						continue
					}
					saved++
					got := string(res.writes[0].data)
					now := values(t, got)
					want := []string{proto}
					if src != "" && proto != "http" {
						want = append(want, "http")
						slices.Sort(want)
					}
					if tops := keysOf(now); !slices.Equal(tops, want) {
						t.Fatalf("%q: sections %v\n%s", where, tops, got)
					}
					routers := []string{"web"}
					if src != "" && proto == "http" {
						routers = []string{"other", "same", "web"}
					}
					if r := keysOf(now, proto, "routers"); !slices.Equal(r, routers) {
						t.Fatalf("%q: routers %v\n%s", where, r, got)
					}
					if extra := keysOf(now, proto, "routers", "web"); slices.Contains(extra, "evil") {
						t.Fatalf("%q: a key from the value\n%s", where, got)
					}
					if src != "" && proto == "http" && !strings.HasPrefix(got, src[:strings.Index(src, "  services:")]) {
						t.Fatalf("%q: other lines changed\n%s", where, got)
					}
					if field == "httpRule" || field == "tcpRule" {
						if !holds(now, strings.TrimSpace(text)) {
							t.Errorf("%q: the value is not in the file\n%s", where, got)
						}
					}
				}
			}
		}
	}
	if saved < 1000 {
		t.Errorf("only %d saves", saved)
	}
}

func TestLinesOfListFieldsAreSplit(t *testing.T) {
	base := url.Values{"serviceName": {"web"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"}}
	for _, f := range []string{"tlsWildcardSans", "peerCertSans"} {
		form := url.Values{}
		for k, v := range base {
			form[k] = v
		}
		form.Set(f, "a.example.com\nb.example.com")
		if res, err := Save(editEnv(t, yamlrt.Map{}), SaveInput{Form: form, Settings: saveSettings()}); err != nil || res.Status != 200 {
			t.Errorf("%s split by lines: %v %+v", f, err, res)
		}
	}
	pretty := url.Values{"serviceName": {"web"}, "backendsJsonHttp": {"{\n  \"servers\": [{\"host\": \"h\"}]\n}"}}
	if res, err := Save(editEnv(t, yamlrt.Map{}), SaveInput{Form: pretty, Settings: saveSettings()}); err != nil || res.Status != 200 {
		t.Errorf("pretty backend JSON: %v %+v", err, res)
	}
}
