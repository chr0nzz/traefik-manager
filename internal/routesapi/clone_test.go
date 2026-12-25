package routesapi

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestACloneFromAnotherFileKeepsTheTemplatesOfItsDomains(t *testing.T) {
	const domains = "tls: {certResolver: le, domains: [{main: first.test}, {main: '{{ env \"DOMAIN\" }}', sans: ['*.{{ env \"DOMAIN\" }}']}]}"
	const source = "http:\n  routers:\n    src: {rule: 'Host(`a.test`)', service: s, " + domains + "}\ntcp:\n  routers:\n    src: {rule: 'HostSNI(`a.test`)', service: s, " + domains + "}\n"
	for name, more := range map[string]url.Values{"http": {"tlsWildcardMain": {"q.test"}}, "tcp": {"useTls": {"true"}, "tcpRule": {"HostSNI(`copy.test`)"}}} {
		for _, from := range []url.Values{{"cloneOf": {"src"}, "cloneOfFile": {"b.yml"}}, {"cloneOf": {"b.yml::src"}}, {"cloneOf": {"src"}}} {
			h := newEntityGate(t, "http:\n  middlewares:\n    other: {headers: {customRequestHeaders: {X: '{{ .Other }}'}}}\n", source, "")
			form := url.Values{"serviceName": {"copy"}, "protocol": {name}, "subdomain": {"copy.test"}, "targetIp": {"10.0.0.1", "10.0.0.1"}, "targetPort": {"80", "80"}, "certResolver": {"le", "le"}, "configFile": {filepath.Base(h.cfg)}}
			for _, extra := range []url.Values{more, from} {
				for k, v := range extra {
					form[k] = v
				}
			}
			w := h.do("POST", "/save", form.Encode(), formHeaders)
			now, _ := os.ReadFile(h.cfg)
			if w.Code != 200 || strings.Contains(string(now), "__TM_") || strings.Count(string(now), `env "DOMAIN"`) != 2 || !strings.Contains(string(now), "{{ .Other }}") {
				t.Errorf("%s from %v: %d %s\n%s", name, from, w.Code, w.Body, now)
			}
		}
	}
}
