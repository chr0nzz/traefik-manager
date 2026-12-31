package routesapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func tlsServer(t *testing.T, curves []tls.CurveID, handler http.HandlerFunc) string {
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{CurvePreferences: curves}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(body))
	}
}

func TestTheWayIsTestedWithARealRequest(t *testing.T) {
	const tm = `{"ok": false, "auth_required": true, "error": "Not authenticated"}`
	for name, tc := range map[string]struct {
		curves []tls.CurveID
		answer http.HandlerFunc
		want   string
	}{
		"Traefik Manager":          {nil, says(401, tm), wayOK},
		"without sign-in":          {nil, says(200, `{"ok": true}`), wayOK},
		"a handshake, but 421":     {nil, says(421, "Misdirected Request"), wayMoved},
		"only post-quantum":        {[]tls.CurveID{tls.X25519MLKEM768}, says(401, tm), wayNo},
		"a sign-in page in front":  {nil, says(302, ""), wayFront},
		"another 401":              {nil, says(401, "no"), wayFront},
		"nothing behind the route": {nil, says(502, ""), wayUnknown},
		"no such route":            {nil, says(404, "404 page not found"), wayUnknown},
	} {
		if got, _ := wayRequest(context.Background(), "https", tlsServer(t, tc.curves, tc.answer), "tm.test", ""); got != tc.want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got, _ := wayRequest(context.Background(), "https", "127.0.0.1:1", "tm.test", ""); got != wayUnknown {
		t.Errorf("nobody there: %s", got)
	}
}

func TestAnOpenAndTestedWayNeedsNoConfirmation(t *testing.T) {
	status := 401
	at := tlsServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "tm.test" {
			t.Errorf("asked %s", r.Host)
		}
		says(status, `{"ok": false, "auth_required": true}`)(w, r)
	})
	_, port, _ := net.SplitHostPort(at)
	h, tr := pqGate(t, pqFileA, pqFileB)
	tr.address = ":" + port
	h.must("keep")
	tr.kept()
	_, seen, _ := h.pq("GET", "", nil)
	if _, got, raw := h.pq("GET", "?test=1", nil); len(got.Way) != 1 || got.Way[0].Result != wayOK || got.Way[0].Host != "tm.test" {
		t.Fatalf("%s", raw)
	}
	status = 421
	if code, got, raw := h.pq("POST", "", map[string]any{"do": "on", "seen": seen.On.Seen, "accept": "not_ready"}); code != 409 || got.Code != "needs_lockout" {
		t.Errorf("421: %d %s", code, raw)
	}
	status = 401
	if code, _, raw := h.pq("POST", "", map[string]any{"do": "on", "seen": seen.On.Seen, "accept": "not_ready"}); code != 200 {
		t.Errorf("%d %s", code, raw)
	}
}

func TestRoutesThatLeadHereAreFoundByAsking(t *testing.T) {
	tm := httptest.NewServer(says(401, `{"ok": false, "auth_required": true}`))
	other := httptest.NewServer(says(401, `{"ok": false}`))
	defer tm.Close()
	defer other.Close()
	h, tr := pqGate(t, strings.Replace(pqFileA, "    mtls:", "    two: {rule: a, service: s, tls: {}}\n    mtls:", 1), pqFileB)
	tr.routers["http"] = append(tr.routers["http"], liveRouter("two@file", "Host(`two.test`)", "", "service", "tm"), liveRouter("no@file", "Host(`no.test`)", "", "service", "other"))
	service := func(name, url string) map[string]any {
		return map[string]any{"name": name, "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": url}}}}
	}
	tr.services = []any{service("tm@file", tm.URL), service("other@file", strings.Replace(other.URL, "127.0.0.1", "localhost", 1)), service("s@file", "http://10.0.0.1")}
	_, seen, raw := h.pq("GET", "", nil)
	if len(seen.Also) != 1 || seen.Also[0].Routes[0] != "two@file" || !strings.Contains(diffOf(seen.Keep), "two:") {
		t.Errorf("%s", raw)
	}
}

func TestTheMarkOfABrowser(t *testing.T) {
	h, _ := pqGate(t, pqFileA, pqFileB)
	var lines []string
	readable := true
	h.api.LogLines = func(*gate.Call, int64) ([]string, bool) { return lines, readable }
	line := func(mark, more string) string {
		return fmt.Sprintf(`{"RequestPath":"/api/post-quantum-only?mark=%s",%s"RequestScheme":"https"}`, mark, more)
	}
	for name, tc := range map[string]struct {
		header map[string]string
		log    func(mark string) []string
		want   string
	}{
		"new browser":     {nil, func(m string) []string { return []string{line(m, `"TLSCurve":"X25519MLKEM768",`), "{}"} }, "pq "},
		"old browser":     {nil, func(m string) []string { return []string{line(m, `"TLSCurve":"X25519",`)} }, "classic "},
		"TLS 1.2 and RSA": {nil, func(m string) []string { return []string{line(m, `"TLSVersion":"1.2",`)} }, "classic "},
		"field missing":   {nil, func(m string) []string { return []string{line(m, `"TLSVersion":"1.3",`)} }, "unknown no_field"},
		"common format":   {nil, func(m string) []string { return []string{`1.2.3.4 - - [x] "GET /?mark=` + m + `"`} }, "unknown not_json"},
		"not there":       {nil, func(string) []string { return []string{line("b", `"TLSCurve":"X25519",`)} }, "unknown not_in_log"},
		"Cloudflare":      {map[string]string{"CF-Ray": "1"}, func(m string) []string { return []string{line(m, `"TLSCurve":"X25519MLKEM768",`)} }, "unknown proxy"},
		"two proxies":     {map[string]string{"X-Forwarded-For": "1.1.1.1, 2.2.2.2"}, func(m string) []string { return []string{line(m, `"TLSCurve":"X25519MLKEM768",`)} }, "unknown proxy"},
		"no log":          {nil, nil, "unknown no_log"},
	} {
		_, made, _ := h.pq("GET", "?mark=new", nil)
		if len(made.Mark) != 32 {
			t.Fatalf("mark %q", made.Mark)
		}
		if w := h.do("GET", "/api/post-quantum-only?mark="+made.Mark, "", tc.header); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if readable = tc.log != nil; readable {
			lines = tc.log(made.Mark)
		}
		if _, got, raw := h.pq("GET", "?curve="+made.Mark, nil); got.Browser+" "+got.Reason != tc.want {
			t.Errorf("%s: %s", name, raw)
		}
	}
	lines = []string{line("own", `"TLSCurve":"X25519",`)}
	if w := h.do("GET", "/api/post-quantum-only?mark=own", "", nil); w.Code != 404 {
		t.Errorf("a mark nobody gave out: %d", w.Code)
	}
	if _, got, raw := h.pq("GET", "?curve=own", nil); got.Browser != "unknown" || got.Reason != "not_seen" {
		t.Errorf("%s", raw)
	}
}

func TestMarksStayFew(t *testing.T) {
	var m wayMarks
	start := time.Unix(1000, 0)
	for i := range 500 {
		m.make(start.Add(time.Duration(i) * time.Millisecond))
	}
	if len(m.list) > marksKept {
		t.Errorf("%d marks", len(m.list))
	}
	mark := m.make(start.Add(time.Hour))
	if len(m.list) != 1 || !m.use(mark, false) || m.take(mark) == nil {
		t.Errorf("old marks stay: %d", len(m.list))
	}
}

func TestTheIdleTimeOfTheWay(t *testing.T) {
	h, tr := pqGate(t, pqFileA, pqFileB)
	tr.points = `[{"name":"web","address":":80","transport":{"respondingTimeouts":{"idleTimeout":"10m0s"}}},{"name":"websecure","address":":1","transport":{"respondingTimeouts":{"idleTimeout":"1m30s"}}}]`
	if _, seen, raw := h.pq("GET", "", nil); seen.Idle != 90 {
		t.Errorf("%s", raw)
	}
	var list []any
	if json.Unmarshal([]byte(tr.points), &list) != nil {
		t.Fatal("points")
	}
}

func TestTheRouteIsNamedFromTheDirectPort(t *testing.T) {
	tm := httptest.NewServer(says(401, `{"ok": false, "auth_required": true}`))
	defer tm.Close()
	h, tr := pqGate(t, pqFileA, pqFileB)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(raw), pqSettings, "", 1)), 0o600)
	tr.services = []any{map[string]any{"name": "s@file", "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": strings.Replace(tm.URL, "127.0.0.1", "localhost", 1)}}}}}
	_, seen, answer := h.pq("GET", "?hostname=192.168.1.5", nil)
	if seen.Own.State != "keep" || !slices.Contains(seen.Own.Routes, "tm@file") || seen.Here || !seen.Keep.Offer {
		t.Errorf("%s", answer)
	}
	if isOwn(context.Background(), "nobody.invalid", ownNames(), map[string]bool{}) || !isOwn(context.Background(), "localhost", map[string]bool{"127.0.0.1": true, "::1": true}, map[string]bool{}) {
		t.Error("names are not compared by address")
	}
}
