package routesapi

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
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

func thisTM(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.URL.Path, wayPath)
	json.NewEncoder(w).Encode(map[string]any{"way": wayAnswer(token)})
}

func TestTheWayIsTestedWithARealRequest(t *testing.T) {
	const tm = `{"ok": false, "auth_required": true, "error": "Not authenticated"}`
	for name, tc := range map[string]struct {
		curves []tls.CurveID
		answer http.HandlerFunc
		want   string
	}{
		"Traefik Manager":          {nil, thisTM, wayOK},
		"another Traefik Manager":  {nil, says(401, tm), wayFront},
		"a service that says ok":   {nil, says(200, `{"ok": true, "way": true}`), wayFront},
		"an answer kept from once": {nil, says(200, `{"way": "`+wayAnswer("0123")+`"}`), wayFront},
		"a handshake, but 421":     {nil, says(421, "Misdirected Request"), wayMoved},
		"only post-quantum":        {[]tls.CurveID{tls.X25519MLKEM768}, thisTM, wayNo},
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

func TestAClientCertificateIsNotARefusal(t *testing.T) {
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		for kind, want := range map[tls.ClientAuthType]string{tls.RequireAnyClientCert: wayCert, tls.VerifyClientCertIfGiven: wayOK, tls.NoClientCert: wayOK} {
			srv := httptest.NewUnstartedServer(http.HandlerFunc(thisTM))
			srv.TLS = &tls.Config{ClientAuth: kind, MinVersion: version, MaxVersion: version}
			srv.StartTLS()
			got, _ := wayRequest(context.Background(), "https", srv.Listener.Addr().String(), "tm.test", "")
			srv.Close()
			if got != want || wayPassed([]wayTest{{Result: got}}) != (want == wayOK) {
				t.Errorf("%s, %s: %s", tls.VersionName(version), kind, got)
			}
		}
	}
}

func TestTheErrorAfterAClientCertificateNeverMatters(t *testing.T) {
	was := wayDial
	defer func() { wayDial = was }()
	for name, broken := range map[string]error{"closed": io.EOF, "reset": syscall.ECONNRESET, "timed out": os.ErrDeadlineExceeded} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(thisTM))
		srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS13}
		srv.StartTLS()
		wayDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			return &cutConn{Conn: c, err: broken}, err
		}
		if got, _ := wayRequest(context.Background(), "https", "x", "tm.invalid", ""); got != wayCert {
			t.Errorf("%s: %s", name, got)
		}
		srv.Close()
	}
}

type cutConn struct {
	net.Conn
	reads int
	err   error
}

func (c *cutConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.reads += n; err == nil && n > 0 && n < 200 && c.reads > n && b[0] != 22 {
		return 0, c.err
	}
	return n, err
}

func TestTheNameIsLookedUpWithoutASearchDomain(t *testing.T) {
	was, asked := wayDial, []string{}
	defer func() { wayDial = was }()
	var mu sync.Mutex
	wayDial = func(_ context.Context, _, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, address)
		return nil, errors.New("not here")
	}
	h, _ := pqGate(t, strings.Replace(pqFileA, "tls: {certResolver: le}", "tls: {options: tm-compatible}", 1)+"    tm-compatible: {minVersion: VersionTLS12}\n", pqFileB)
	if _, got, raw := h.pq("GET", "?test=1&port=8443", nil); len(got.Way) != 1 || got.Way[0].Result != wayUnknown || len(asked) == 0 || asked[len(asked)-1] != "tm.test.:8443" {
		t.Errorf("%v %s", asked, raw)
	}
}

func TestAnOpenAndTestedWayNeedsNoConfirmation(t *testing.T) {
	status := 200
	at := tlsServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "tm.test" {
			t.Errorf("asked %s", r.Host)
		}
		if w.WriteHeader(status); status == 200 {
			thisTM(w, r)
		}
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
	status = 200
	if code, _, raw := h.pq("POST", "", map[string]any{"do": "on", "seen": seen.On.Seen, "accept": "not_ready"}); code != 200 {
		t.Errorf("%d %s", code, raw)
	}
}

func TestRoutesThatLeadHereAreFoundByAsking(t *testing.T) {
	tm := httptest.NewServer(http.HandlerFunc(thisTM))
	other := httptest.NewServer(says(200, `{"ok": true}`))
	defer tm.Close()
	defer other.Close()
	h, tr := pqGate(t, strings.Replace(pqFileA, "    mtls:", "    two: {rule: \"Host(`two.test`)\", service: s, tls: {}}\n    mtls:", 1), pqFileB)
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
	tm := httptest.NewServer(http.HandlerFunc(thisTM))
	defer tm.Close()
	h, tr := pqGate(t, pqFileA, pqFileB)
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, []byte(strings.Replace(string(raw), pqSettings, "", 1)), 0o600)
	tr.services = []any{map[string]any{"name": "s@file", "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": strings.Replace(tm.URL, "127.0.0.1", "localhost", 1)}}}}}
	_, seen, answer := h.pq("GET", "?hostname=192.168.1.5", nil)
	if seen.Own.State != "keep" || !slices.Contains(seen.Own.Routes, "tm@file") || seen.Here || !seen.Keep.Offer {
		t.Errorf("%s", answer)
	}
}

func TestTheSmallAnswerOfTheTest(t *testing.T) {
	h, tr := pqGate(t, pqFileA, pqFileB)
	asked := 0
	tr.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { asked++; tr.serve(w, r) })
	token := strings.Repeat("0a", 16)
	if w := h.do("GET", wayPath+token, "", nil); w.Code != 200 || !isThisTM(w.Body.Bytes(), token) || isThisTM(w.Body.Bytes(), strings.Repeat("0b", 16)) || w.Body.Len() > 100 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	for _, bad := range []string{"x", "", strings.Repeat("0a", 17), strings.Repeat("zz", 16)} {
		if w := h.do("GET", wayPath+bad, "", nil); w.Code != 404 {
			t.Errorf("%q: %d %s", bad, w.Code, w.Body)
		}
	}
	if asked > 0 {
		t.Errorf("the answer asked Traefik %d times", asked)
	}
}

func TestSilentServicesAreNamedInAFewSeconds(t *testing.T) {
	quiet, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer quiet.Close()
	h, tr := pqGate(t, pqFileA, pqFileB)
	for i := range 40 {
		name := fmt.Sprintf("s%d", i)
		tr.routers["http"] = append(tr.routers["http"], liveRouter(name+"@docker", "Host(`"+name+".test`)", "", "service", name))
		tr.services = append(tr.services, map[string]any{"name": name + "@docker", "loadBalancer": map[string]any{"servers": []any{map[string]any{"url": fmt.Sprintf("http://%s/%d", quiet.Addr(), i)}}}})
	}
	start := time.Now()
	_, seen, raw := h.pq("GET", "", nil)
	if took := time.Since(start); took > 6*time.Second || len(seen.Silent) != 40 || seen.Own.State != "keep" {
		t.Errorf("%s %d %s", took, len(seen.Silent), raw)
	}
}
