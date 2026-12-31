package agentrole

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

func example(path string) string { return strings.ReplaceAll(path, argument, "x.yml") }

func codeOf(w *httptest.ResponseRecorder) string {
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	code, _ := m["code"].(string)
	return code
}

func TestTheTableHoldsEveryRouteOnce(t *testing.T) {
	a := within(t, t.TempDir())
	seen := map[string]bool{}
	mainOnly := []string{}
	for _, r := range a.routes {
		name := r.method + " " + r.path
		if seen[name] || r.serve == nil || !strings.HasPrefix(r.path, "/api/") || strings.Count(r.path, argument) > 1 {
			t.Errorf("bad row %s", name)
		}
		seen[name] = true
		if r.mainOnly {
			mainOnly = append(mainOnly, name)
		}
		for _, other := range a.routes {
			if _, ok := other.match(r.method, example(r.path)); ok && other.path != r.path {
				t.Errorf("%s is also %s", name, other.path)
			}
		}
	}
	if len(seen) != 42 {
		t.Errorf("%d routes, the agent has 42 next to /health", len(seen))
	}
	if got := strings.Join(mainOnly, ","); got != "POST /api/keys,DELETE /api/keys/{}" {
		t.Errorf("main key only: %s", got)
	}
	src, err := os.ReadFile(filepath.Join("..", "..", "contract", "agent-v1", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "&& m == http.Method"); n != len(seen)-1 || !seen["GET /api/logs/pq"] {
		t.Errorf("the v1 agent has %d routes, the table %d, one is new", n, len(seen))
	}
}

func TestEveryRouteRefusesCallersWithoutAKey(t *testing.T) {
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0", "CROWDSEC_LAPI_URL=http://127.0.0.1:1")
	a.wrongKeys.perMinute = 0
	id, deleted, err := a.keys.create("gone")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.keys.delete(id); err != nil {
		t.Fatal(err)
	}
	_, named, err := a.keys.create("phone")
	if err != nil {
		t.Fatal(err)
	}
	stored := a.keys.current()[0].KeyHash
	callers := map[string][]string{
		"nothing": nil, "empty": {"X-Api-Key", ""}, "wrong": {"X-Api-Key", "wrong"}, "deleted": {"X-Api-Key", deleted},
		"the stored hash": {"X-Api-Key", stored}, "part of the key": {"X-Api-Key", mainKey[:len(mainKey)-1]}, "longer": {"X-Api-Key", mainKey + "x"},
		"wrong bearer": {"Authorization", "Bearer x"}, "empty bearer": {"Authorization", "Bearer "},
		"host session": {"Cookie", "session=eyJhdXRoIjp0cnVlfQ.x.y", "X-CSRF-Token", "testtoken", "X-Requested-With", "fetch"},
	}
	ran := 0
	for _, r := range append(a.routes, route{method: "GET", path: "/api/none"}, route{method: "GET", path: "/api/"}) {
		for name, header := range callers {
			req := httptest.NewRequest(r.method, example(r.path), strings.NewReader("{}"))
			for i := 0; i < len(header); i += 2 {
				req.Header.Set(header[i], header[i+1])
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			if w.Code != 401 || codeOf(w) != "unauthorized" {
				t.Errorf("%s %s with %s: %d %s", r.method, r.path, name, w.Code, w.Body)
			}
			ran++
		}
	}
	for _, r := range a.routes {
		w := a.ask(r.method, example(r.path), "{}", named)
		if r.mainOnly {
			if w.Code != 403 || codeOf(w) != "main_key_required" || !strings.Contains(w.Body.String(), "TMA_API_KEY") {
				t.Errorf("%s %s with an extra key: %d %s", r.method, r.path, w.Code, w.Body)
			}
		} else if code := codeOf(w); w.Code == 401 || w.Code == 403 || code == "not_found" {
			t.Errorf("%s %s with an extra key: %d %s", r.method, r.path, w.Code, w.Body)
		}
	}
	if len(a.keys.current()) != 1 || ran != 440 {
		t.Fatalf("%d keys, %d refusals", len(a.keys.current()), ran)
	}
}

func TestUnfinishedRoutesAnswer501(t *testing.T) {
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("[]")) }))
	defer quiet.Close()
	a := within(t, t.TempDir(), "TRAEFIK_API_URL="+quiet.URL)
	unfinished := 0
	for _, r := range a.routes {
		w := a.ask(r.method, example(r.path), "{}", mainKey)
		if r.path == "/api/backup/git/push" && strings.Contains(w.Body.String(), noRepository) {
			continue
		}
		if w.Code >= 500 && (w.Code != 501 || codeOf(w) != "not_available") {
			t.Errorf("%s %s: %d %s", r.method, r.path, w.Code, w.Body)
		}
		if w.Code == 501 {
			unfinished++
		}
	}
	if want := 41 - 4 - 11 - 8 - 5 - 6 - 7; unfinished != want {
		t.Errorf("%d routes answer 501, want %d: lower this number with each finished area", unfinished, want)
	}
	if strings.Contains(a.out.String(), "failed:") {
		t.Error(a.out)
	}
}

func TestNoHostRouteIsReachable(t *testing.T) {
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0")
	raw, err := os.ReadFile(filepath.Join("..", "..", "contract", "routes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	shared := map[string]bool{}
	for _, r := range a.routes {
		shared[r.method+" "+r.path] = true
	}
	hole := regexp.MustCompile(`<[^>]+>`)
	checked, both := 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		method, path, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		if shared[method+" "+hole.ReplaceAllString(path, argument)] {
			both++
			continue
		}
		checked++
		w := a.ask(method, hole.ReplaceAllString(path, "x"), "", mainKey)
		if w.Code != 404 && !(strings.HasPrefix(path, "/api/traefik/router/") && method == "GET") {
			t.Errorf("%s: %d %s", line, w.Code, w.Body)
		}
	}
	if checked < 120 || both < 10 {
		t.Fatalf("%d checked, %d shared", checked, both)
	}
}

func rawAsk(t *testing.T, url, request string) string {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprint(conn, request)
	line, _ := bufio.NewReader(conn).ReadString('\n')
	return strings.TrimSpace(line)
}

func TestOddPathsReachNothing(t *testing.T) {
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0")
	reached := ""
	for i := range a.routes {
		name := a.routes[i].path
		a.routes[i].serve = func(w http.ResponseWriter, c *call) { reached = name + " " + c.Arg; reply(w, 1) }
	}
	srv := httptest.NewServer(a)
	defer srv.Close()
	for _, p := range []string{"//api/keys", "/api//keys", "/api/keys/", "/api/./keys", "/api/x/../keys", "/api/restore/../keys", "/api/restore/a/../b", "/api/restore//a",
		"/api/%2e%2e/api/keys", "/api/..;/keys", "/api/keys;x", "/api/keys%3Fx", `/api\keys`, "/api/KEYS", "/api/keys%20", "/api/keys%00", "/api%2Fkeys/", "/%61pi/keys/",
		"/api/routes/raw", "/api/backup/git/commit/diff", "/api/routes//raw", "/health/", "/health/../api/keys", "/HEALTH", "/", "*"} {
		for _, method := range []string{"GET", "POST"} {
			reached = ""
			got := rawAsk(t, srv.URL, method+" "+p+" HTTP/1.1\r\nHost: a\r\nX-Api-Key: "+mainKey+"\r\nConnection: close\r\n\r\n")
			if !strings.Contains(got, " 404 ") && !strings.Contains(got, " 400 ") || reached != "" {
				t.Errorf("%s %s: %s, reached %q", method, p, got, reached)
			}
		}
	}
	for p, want := range map[string]string{"/api/restore/a%2Fb": "/api/restore/{} a/b", "/api/restore/%2e%2e": "/api/restore/{} ..", "/api/restore/..%2Fa": "/api/restore/{} ../a",
		"/api/routes/dynamic.yml::a%2Fb/raw": "/api/routes/{}/raw dynamic.yml::a/b", "/api/restore/": "/api/restore/{} "} {
		if rawAsk(t, srv.URL, "POST "+p+" HTTP/1.1\r\nHost: a\r\nX-Api-Key: "+mainKey+"\r\nConnection: close\r\n\r\n"); reached != want {
			t.Errorf("%s: %q, want %q", p, reached, want)
		}
	}
}

func TestOrderOfTheChecks(t *testing.T) {
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=1", "TMA_MAX_BODY_MB=1")
	_, named, _ := a.keys.create("x")
	big := strings.Repeat("x", 1<<20+1)
	fresh := func() { clear(a.requests.callers); clear(a.wrongKeys.callers) }
	fresh()
	if w := a.ask("POST", "/api/keys", big, "wrong"); w.Code != 401 {
		t.Errorf("the key comes before the body size: %d", w.Code)
	}
	if w := a.ask("POST", "/api/keys", big, "wrong"); w.Code != 429 {
		t.Errorf("wrong keys are not limited: %d", w.Code)
	}
	if w := a.ask("GET", "/api/keys", "", mainKey); w.Code != 200 {
		t.Errorf("wrong keys use up the limit of a right one: %d", w.Code)
	}
	if w := a.ask("GET", "/api/keys", "", mainKey); w.Code != 429 {
		t.Errorf("a right key has no limit: %d", w.Code)
	}
	if w := a.ask("GET", "/api/keys", "", ""); w.Code != 429 {
		t.Errorf("a missing key is not limited like a wrong one: %d", w.Code)
	}
	fresh()
	if w := a.ask("POST", "/api/none", big, mainKey); w.Code != 413 || codeOf(w) != "body_too_large" || !strings.Contains(w.Body.String(), `"limit":1`) {
		t.Errorf("the body size comes before the route: %d %s", w.Code, w.Body)
	}
	fresh()
	if w := a.ask("POST", "/api/keys", big, named); w.Code != 413 {
		t.Errorf("the body size comes before the key kind: %d", w.Code)
	}
	fresh()
	req := httptest.NewRequest("POST", "/api/keys", strings.NewReader(`{"name":"`+big+`"}`))
	req.ContentLength = -1
	req.Header.Set("X-Api-Key", mainKey)
	w := httptest.NewRecorder()
	if a.ServeHTTP(w, req); w.Code != 400 || len(a.keys.current()) != 1 {
		t.Errorf("a body of unknown size over the limit: %d", w.Code)
	}
}

func TestWrongKeysHaveTheirOwnLimit(t *testing.T) {
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0")
	_, named, _ := a.keys.create("x")
	now := time.Now()
	a.wrongKeys.now = func() time.Time { return now }
	refused := map[int]int{}
	for range 1000 {
		refused[a.ask("GET", "/api/keys", "", "wrong").Code]++
	}
	if refused[401] != wrongKeysPerMinute || refused[429] != 1000-wrongKeysPerMinute {
		t.Fatalf("%v", refused)
	}
	for _, key := range []string{mainKey, named} {
		if w := a.ask("GET", "/api/keys", "", key); w.Code != 200 {
			t.Fatalf("a right key is blocked: %d", w.Code)
		}
	}
	now = now.Add(time.Second)
	if w := a.ask("GET", "/api/keys", "", "wrong"); w.Code != 401 {
		t.Fatalf("the limit does not recover: %d", w.Code)
	}
}

func TestWrongKeysNeverLockOutTheRightKey(t *testing.T) {
	for limit, wrong := range map[string]int{"": 300, "0": 300, "5": 5, "1000": 300} {
		a := within(t, t.TempDir(), "TMA_RATE_LIMIT="+limit)
		now := time.Now()
		a.wrongKeys.now, a.requests.now = func() time.Time { return now }, func() time.Time { return now }
		counted := map[int]int{}
		for i := range 1500 {
			key := "wrong"
			if i%2 == 0 {
				key = ""
			}
			counted[a.ask("GET", "/api/keys", "", key).Code]++
		}
		if counted[401] != wrong || counted[429] != 1500-wrong {
			t.Errorf("TMA_RATE_LIMIT=%s: %v, want %d answers", limit, counted, wrong)
		}
		if w := a.ask("GET", "/api/keys", "", mainKey); w.Code != 200 {
			t.Errorf("TMA_RATE_LIMIT=%s: the right key is locked out: %d", limit, w.Code)
		}
	}
}

func TestAShortMainKeyIsLimitedBeforeItIsChecked(t *testing.T) {
	short := strings.Repeat("k", longKey-1)
	for limit, guesses := range map[string]int{"0": 300, "300": 300, "5": 5, "100000": 300} {
		a := within(t, t.TempDir(), "TMA_RATE_LIMIT="+limit)
		a.cfg.APIKey = short
		_, extra, _ := a.keys.create("x")
		now := time.Now()
		a.wrongKeys.now, a.requests.now = func() time.Time { return now }, func() time.Time { return now }
		if limit != "5" {
			for i := range 299 {
				if w := a.ask("GET", "/api/keys", "", short); w.Code != 200 {
					t.Fatalf("TMA_RATE_LIMIT=%s: right key %d: %d", limit, i, w.Code)
				}
			}
			now = now.Add(time.Minute)
		}
		counted := map[int]int{}
		for i := range 1000 {
			counted[a.ask("GET", "/api/keys", "", fmt.Sprint("guess", i)).Code]++
		}
		if counted[401] != guesses || counted[429] != 1000-guesses {
			t.Errorf("TMA_RATE_LIMIT=%s: %v, want %d guesses", limit, counted, guesses)
		}
		for _, key := range []string{short, extra} {
			if w := a.ask("GET", "/api/keys", "", key); w.Code != 429 {
				t.Errorf("TMA_RATE_LIMIT=%s: the answer tells a right key from a wrong one: %d", limit, w.Code)
			}
		}
		now = now.Add(time.Minute)
		if w := a.ask("GET", "/api/keys", "", short); w.Code != 200 {
			t.Errorf("TMA_RATE_LIMIT=%s: the limit does not recover: %d", limit, w.Code)
		}
	}
	a := within(t, t.TempDir(), "TMA_RATE_LIMIT=0")
	a.cfg.APIKey = short
	for i := range 1000 {
		if w := a.ask("GET", "/api/keys", "", short); w.Code != 200 {
			t.Fatalf("right key %d uses up the limit of wrong ones: %d", i, w.Code)
		}
	}
	a = within(t, t.TempDir(), "TMA_RATE_LIMIT=1")
	a.cfg.APIKey = short + "k"
	for range 5 {
		a.ask("GET", "/api/keys", "", "wrong")
	}
	if w := a.ask("GET", "/api/keys", "", short+"k"); w.Code != 200 {
		t.Errorf("a key of %d characters counts as short: %d", longKey, w.Code)
	}
}

func TestExtraKeysAreAlwaysLong(t *testing.T) {
	a := within(t, t.TempDir())
	for range 50 {
		if _, key, err := a.keys.create("x"); err != nil || len(key) != 64 {
			t.Fatalf("%d characters, %v", len(key), err)
		}
	}
}

func TestLimiterPerCallerAndRoom(t *testing.T) {
	now := time.Now()
	l := newLimiter(60, func() time.Time { return now })
	for i := range 61 {
		if l.allow("a") != (i < 60) {
			t.Fatalf("call %d", i)
		}
	}
	if !l.allow("b") {
		t.Fatal("another caller is blocked")
	}
	now = now.Add(2 * time.Second)
	if !l.allow("a") || !l.allow("a") || l.allow("a") {
		t.Fatal("one call per second must come back")
	}
	for i := range maxCallers {
		l.allow(fmt.Sprint(i))
	}
	for i := range 3 * maxCallers {
		if l.allow("new" + fmt.Sprint(i)); len(l.callers) > maxCallers {
			t.Fatalf("%d callers kept", len(l.callers))
		}
	}
}

func TestRoomIsMadeWithoutForgettingBusyCallers(t *testing.T) {
	now := time.Now()
	l := newLimiter(60, func() time.Time { return now })
	for i := range maxCallers - 1 {
		l.allow(fmt.Sprint(i))
	}
	now = now.Add(5 * time.Second)
	for range 60 {
		l.allow("busy")
	}
	l.allow("one more")
	if l.allow("busy") {
		t.Fatal("a caller over the limit was forgotten while idle ones could go")
	}
}

func TestHalfSentRequestsEnd(t *testing.T) {
	a := within(t, t.TempDir())
	if s := a.server(); s.ReadHeaderTimeout != 30*time.Second || s.ReadTimeout != time.Minute || a.unsignedBodyTime != 30*time.Second || a.signedBodyTime != 5*time.Minute || s.IdleTimeout != 120*time.Second {
		t.Fatalf("%v %v", s.ReadHeaderTimeout, s.IdleTimeout)
	}
	a.unsignedBodyTime = 300 * time.Millisecond
	srv := httptest.NewUnstartedServer(a)
	a.signedBodyTime = 2 * time.Second
	srv.Config.ReadHeaderTimeout = 300 * time.Millisecond
	srv.Config.ReadTimeout = 2500 * time.Millisecond
	srv.Start()
	defer srv.Close()
	ends := func(name, request string) {
		t.Helper()
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprint(conn, request)
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4096)
		for {
			if _, err := conn.Read(buf); err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					t.Errorf("%s keeps its connection", name)
				}
				return
			}
		}
	}
	soon := func(name, request string) {
		t.Helper()
		began := time.Now()
		ends(name, request)
		if took := time.Since(began); took > 2*time.Second {
			t.Errorf("%s keeps its connection for %s", name, took)
		}
	}
	ends("a half header", "GET /health HTTP/1.1\r\nHost: a\r\n")
	const rest = " HTTP/1.1\r\nHost: a\r\nContent-Length: 100\r\n\r\n{"
	soon("health with a body", "GET /health"+rest)
	soon("an unknown address", "POST /nowhere"+rest)
	soon("an unknown address in chunks", "POST /nowhere HTTP/1.1\r\nHost: a\r\nTransfer-Encoding: chunked\r\n\r\n5\r\na")
	ends("OPTIONS *", "OPTIONS *"+rest)
	ends("the right key", "POST /api/keys HTTP/1.1\r\nX-Api-Key: "+a.cfg.APIKey+rest[len(" HTTP/1.1\r\n")-2:])
	ends("the right key at an unknown address", "POST /api/nowhere HTTP/1.1\r\nX-Api-Key: "+a.cfg.APIKey+rest[len(" HTTP/1.1\r\n")-2:])
	soon("a wrong key without its body", "POST /api/keys HTTP/1.1\r\nHost: a\r\nX-Api-Key: x\r\nContent-Length: 100\r\n\r\n{")
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /api/keys HTTP/1.1\r\nHost: a\r\nX-Api-Key: %s\r\nContent-Length: 15\r\n\r\n{\"name\"", mainKey)
	time.Sleep(600 * time.Millisecond)
	fmt.Fprint(conn, `:"slow"}`)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if line, _ := bufio.NewReader(conn).ReadString('\n'); !strings.Contains(line, " 200 ") {
		t.Errorf("a slow upload with the right key: %q", line)
	}
}

func TestAPanicIsAnError(t *testing.T) {
	a := within(t, t.TempDir())
	a.routes[0].serve = func(http.ResponseWriter, *call) { panic("boom") }
	w := a.ask("GET", "/api/events", "", mainKey)
	if w.Code != 500 || codeOf(w) != "internal_error" || strings.Contains(w.Body.String(), "boom") || !strings.Contains(a.out.String(), "boom") || strings.Contains(a.out.String(), mainKey) {
		t.Fatalf("%d %s\n%s", w.Code, w.Body, a.out)
	}
	a.background(func(context.Context) { panic("behind") })
	if !a.tasks.wait(t.Context()) || !strings.Contains(a.out.String(), "behind") {
		t.Fatal(a.out)
	}
}

func TestHealth(t *testing.T) {
	a := within(t, t.TempDir())
	if w := a.ask("GET", "/health", "", ""); w.Code != 200 || w.Body.String() != `{"ok":true,"version":"`+version.App+"\"}\n" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if version.AgentUserAgent() != "traefik-manager-agent/"+version.App {
		t.Fatal(version.AgentUserAgent())
	}
}

func TestErrorShape(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, 400, "invalid_yaml", map[string]any{"detail": "line 3"}, "invalid YAML: line 3")
	if w.Code != 400 || w.Body.String() != `{"code":"invalid_yaml","error":"invalid YAML: line 3","ok":false,"params":{"detail":"line 3"}}`+"\n" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = httptest.NewRecorder()
	fail(w, 401, "unauthorized", nil, "unauthorized")
	if w.Body.String() != `{"code":"unauthorized","error":"unauthorized","ok":false}`+"\n" {
		t.Fatal(w.Body)
	}
}
