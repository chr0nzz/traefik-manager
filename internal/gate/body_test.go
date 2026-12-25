package gate

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func TestJSONWithoutASessionTokenIsRefusedAfterTheFirstPart(t *testing.T) {
	g, s := unitGate(t, authed, nil)
	for _, cookie := range []*http.Cookie{nil, sessionCookie(t, auth.Session{"csrf_token": ""})} {
		body := &countingReader{r: strings.NewReader(`{"csrf_token":"x","a":"` + strings.Repeat("x", 4<<20) + `"}`)}
		r := httptest.NewRequest("POST", "/api/settings/theme", body)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		s.called = false
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 403 || s.called {
			t.Fatalf("%d, forwarded %v", w.Code, s.called)
		}
		if n := body.n.Load(); n > maxGoBytes+1 {
			t.Fatalf("read %d body bytes before refusing", n)
		}
	}
}

func TestGateBuffersAtMostItsLimit(t *testing.T) {
	g, _ := unitGate(t, authed, nil)
	body := &countingReader{r: strings.NewReader(`{"a":"` + strings.Repeat("x", 4<<20) + `"}`)}
	r := httptest.NewRequest("POST", "/api/settings/theme", body)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(signedIn(t))
	q := g.prepare(r)
	if _, ok := q.readBody(maxJSONBytes); ok {
		t.Fatal("an oversized body was accepted")
	}
	if n := body.n.Load(); n > maxJSONBytes+64<<10 {
		t.Fatalf("buffered %d bytes, limit %d", n, maxJSONBytes)
	}
}

type stubHandler struct{ served bool }

func (h *stubHandler) Prepare(c *Call) bool    { return true }
func (h *stubHandler) Limits(c *Call) []*Limit { return nil }
func (h *stubHandler) Serve(c *Call) Reply     { h.served = true; return Reply{Status: 200} }

func handlerGate(t *testing.T, h Handler) (*Gate, *seen) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(authed), 0o600)
	s := &seen{}
	handlers := everywhere(noting{s})
	handlers["api_otp_status"] = h
	g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
		Getenv:   func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] },
		Handlers: handlers, Rates: &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	return g, s
}

func TestBodiesOverTheLimitAreRefused(t *testing.T) {
	h := &stubHandler{}
	g, s := handlerGate(t, h)
	for _, c := range []struct {
		name          string
		size          int
		ctype         string
		cookie, known bool
		want          int
	}{
		{"small", 2, "", true, true, 200}, {"past the first limit", maxGoBytes + 1, "", true, true, 200}, {"at the limit", maxJSONBytes, "", true, true, 200},
		{"over", maxJSONBytes + 1, "", true, true, 413}, {"over, chunked", maxJSONBytes + 1, "", true, false, 413},
		{"form", maxFormBytes, "application/x-www-form-urlencoded", true, true, 200}, {"form over", maxFormBytes + 1, "application/x-www-form-urlencoded", true, false, 413},
		{"nobody", maxJSONBytes + 1, "", false, true, 401}, {"nobody, chunked", 8 << 20, "", false, false, 401},
	} {
		h.served = false
		body := &countingReader{r: strings.NewReader(strings.Repeat("x", c.size))}
		r := httptest.NewRequest("GET", "/api/auth/otp/status", body)
		if r.ContentLength = int64(c.size); !c.known {
			r.ContentLength = -1
		}
		r.Header.Set("Content-Type", c.ctype)
		if c.cookie {
			r.AddCookie(signedIn(t))
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != c.want || h.served != (c.want == 200) || s.called || strings.Contains(w.Body.String(), "too_large") != (c.want == 413) {
			t.Errorf("%s: %d %s, served %v", c.name, w.Code, w.Body, h.served)
		}
		if n := body.n.Load(); n > maxJSONBytes+64<<10 || !c.cookie && n > 2*maxGoBytes {
			t.Errorf("%s: read %d bytes", c.name, n)
		}
	}
}

type decidingHandler struct {
	stubHandler
	goServes bool
	decided  bool
}

func (h *decidingHandler) Decide(c *Call) bool { h.decided = true; return h.goServes }

func TestADeciderThatRefusesIsNeverHandedOver(t *testing.T) {
	for _, goServes := range []bool{true, false} {
		h := &decidingHandler{goServes: goServes}
		g, s := handlerGate(t, h)
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.AddCookie(signedIn(t))
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if !h.decided || h.served != goServes || s.called || w.Code != map[bool]int{true: 200, false: 503}[goServes] {
			t.Fatalf("go serves %v: decided %v, served %v, forwarded %v, %d", goServes, h.decided, h.served, s.called, w.Code)
		}
	}
	h := &decidingHandler{goServes: false}
	g, s := handlerGate(t, h)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/api/auth/otp/status", nil))
	if h.decided || h.served || s.called || w.Code != 401 {
		t.Fatalf("anonymous: decided %v, served %v, forwarded %v, status %d", h.decided, h.served, s.called, w.Code)
	}
}

func TestSlowBodyTimesOut(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = old })
	g, s := unitGate(t, authed, nil)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cookie := signedIn(t)
	io.WriteString(conn, "POST /api/settings/theme HTTP/1.1\r\nHost: tm\r\nContent-Type: application/json\r\n"+
		"Cookie: "+cookie.String()+"\r\nContent-Length: 100000\r\n\r\n{\"a\":")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no answer to a stalled body: %v", err)
	}
	if resp.StatusCode != http.StatusRequestTimeout || s.called {
		t.Fatalf("%d, forwarded %v", resp.StatusCode, s.called)
	}
}

func TestSlowBodyOnAGoRouteTimesOut(t *testing.T) {
	old := bodyReadTimeout
	bodyReadTimeout = 300 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = old })
	h := &stubHandler{}
	g, s := handlerGate(t, h)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cookie := signedIn(t)
	io.WriteString(conn, "GET /api/auth/otp/status HTTP/1.1\r\nHost: tm\r\n"+
		"Cookie: "+cookie.String()+"\r\nContent-Length: 1000\r\n\r\n{")
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("no answer to a stalled body: %v", err)
	}
	if resp.StatusCode != http.StatusRequestTimeout || s.called || h.served {
		t.Fatalf("%d, forwarded %v, served %v", resp.StatusCode, s.called, h.served)
	}
}
