package routesapi

import (
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestRawSaveMarkersStayInTheEditedRoute(t *testing.T) {
	body := `{"content": "http:\n  routers:\n    base: {rule: \"Host(` + "`{{ env \\\"H\\\" }}`" + `)\", service: s}\n"}`
	for _, other := range []string{"Host(`__TM_USER_0__`)", "Host(`plain`)"} {
		h := newHelpGate(t, "", nil)
		src := "http:\n  routers:\n    base: {rule: Host(`b`), service: s}\n    other: {rule: '" + other + "', service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
		os.WriteFile(h.cfg, []byte(src), 0o644)
		w := h.do("POST", "/api/routes/dynamic.yml::base/raw", body, nil)
		out, _ := os.ReadFile(h.cfg)
		if w.Code != 200 || !strings.Contains(string(out), other) || strings.Count(string(out), `{{ env "H" }}`) != 1 {
			t.Fatalf("%s: %d, %s\n%s", other, w.Code, w.Body.String(), out)
		}
	}
}

const templatedNames = "http:\n  routers:\n    \"{{ env `N` }}-web\": {rule: Host(`w`), service: \"{{ .S }}\"}\n    \"__TM_TEMPLATE_0__-web\": {rule: Host(`m`), service: s}\n    plain: {rule: Host(`p`), service: s}\n" +
	"  services:\n    \"{{ .S }}\": {loadBalancer: {servers: [{url: 'http://t'}]}}\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"

func TestRoutesWithTemplatesInTheirNames(t *testing.T) {
	tpl, marker := "{{ env `N` }}-web", "__TM_TEMPLATE_0__-web"
	for _, id := range []string{tpl, "dynamic.yml::" + tpl, marker} {
		h := newHelpGate(t, "", nil)
		os.WriteFile(h.cfg, []byte(templatedNames), 0o644)
		read := func() string { b, _ := os.ReadFile(h.cfg); return string(b) }
		name := strings.TrimPrefix(id, "dynamic.yml::")
		line := templatedNames[strings.Index(templatedNames, "    \""+name):]
		line = line[:strings.Index(line, "\n")+1]
		at := "/api/routes/" + url.PathEscape(id)
		if w := h.do("GET", at+"/raw", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Host(") {
			t.Fatalf("raw %s: %d %s", id, w.Code, w.Body)
		}
		if w := h.do("POST", at+"/toggle", `{"enable": false}`, nil); w.Code != 200 || strings.Contains(read(), line) || !strings.Contains(read(), "    plain: {") {
			t.Fatalf("off %s: %d %s\n%s", id, w.Code, w.Body, read())
		}
		if saved, _ := readSettings(h.settings); !strings.Contains(string(saved), name) {
			t.Fatalf("saved under another name\n%s", saved)
		}
		if w := h.do("POST", at+"/toggle", `{"enable": true}`, nil); w.Code != 200 || !strings.Contains(read(), line) && id != marker || !strings.Contains(read(), name) || strings.Count(read(), "{{ .S }}") != 2 {
			t.Fatalf("on %s: %d %s\n%s", id, w.Code, w.Body, read())
		}
		if id == marker {
			body := saveBody("moved", "isEdit", "true", "originalId", id, "agent_id", "", "httpRule", "Host(`new`)")
			if w := h.do("POST", "/save", body, formHeaders); w.Code != 200 || strings.Contains(read(), marker) || !strings.Contains(read(), "Host(`new`)") {
				t.Fatalf("save %s: %d %s\n%s", id, w.Code, w.Body, read())
			}
			continue
		}
		if w := h.do("POST", "/delete/"+url.PathEscape(id), "", formHeaders); w.Code != 200 || strings.Contains(read(), name) || strings.Contains(read(), "{{ .S }}") || !strings.Contains(read(), "http://s") {
			t.Fatalf("delete %s: %d %s\n%s", id, w.Code, w.Body, read())
		}
	}
}
