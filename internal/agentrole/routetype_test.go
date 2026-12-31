package agentrole

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	sameHTTP = "http:\n  routers:\n    # the site\n    web:\n      rule: Host(`web.example.test`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:80\n"
	sameTCP  = "tcp:\n  routers:\n    # the database\n    web:\n      rule: HostSNI(`*`)\n      service: web\n  services:\n    web:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.2:5432\n"
)

func TestTheRawEditorOfTheAgentTouchesOneRoute(t *testing.T) {
	for _, id := range []string{"web", "routes.yml::web"} {
		dir := t.TempDir()
		lay(t, dir, map[string]string{"config/routes.yml": sameHTTP + sameTCP})
		a := within(t, dir)
		if w := a.ask("GET", "/api/routes/"+id+"/raw", "", mainKey); w.Code != 200 || !strings.Contains(w.Body.String(), `"proto":"http"`) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		expect(t, a.ask("GET", "/api/routes/"+id+"/raw?protocol=udp", "", mainKey), 404, "route_not_found")
		w := a.ask("GET", "/api/routes/"+id+"/raw?protocol=TCP", "", mainKey)
		var shown struct{ Raw, Proto string }
		json.Unmarshal(w.Body.Bytes(), &shown)
		if w.Code != 200 || shown.Proto != "tcp" || strings.Contains(shown.Raw, "http") {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		renamed := strings.Replace(strings.Replace(shown.Raw, "web:", "db:", 1), "5432", "5433", 1)
		expect(t, a.saveRaw(id, renamed), 409, "route_type_needed")
		expect(t, a.saveRaw(id, renamed, "protocol", "udp"), 404, "route_not_found")
		if got := text(t, dir, "config/routes.yml"); got != sameHTTP+sameTCP {
			t.Fatalf("a refused save changed the file\n%s", got)
		}
		expect(t, a.saveRaw(id, renamed, "protocol", "tcp"), 200, "")
		got := text(t, dir, "config/routes.yml")
		if !strings.HasPrefix(got, sameHTTP) || !strings.Contains(got, "db:") || !strings.Contains(got, "5433") || strings.Count(got, "    web:\n") != 3 {
			t.Errorf("saved\n%s", got)
		}
	}
}

func TestTheAgentDoesNotGuessBetweenFiles(t *testing.T) {
	dir := t.TempDir()
	lay(t, dir, map[string]string{"config/a.yml": sameHTTP, "config/b.yml": sameTCP})
	a := within(t, dir)
	expect(t, a.ask("GET", "/api/routes/b.yml::web/raw", "", mainKey), 200, "")
	expect(t, a.saveRaw("web", strings.Replace(sameTCP, "5432", "5433", 1)), 409, "raw_route_taken")
	expect(t, a.saveRaw("web", strings.Replace(sameTCP, "5432", "5433", 1), "protocol", "tcp"), 200, "")
	if text(t, dir, "config/a.yml") != sameHTTP || !strings.Contains(text(t, dir, "config/b.yml"), "5433") {
		t.Errorf("the wrong file changed")
	}
}
