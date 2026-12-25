package gate

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func shortBodies(t *testing.T, limit time.Duration) {
	old := bodyReadTimeout
	bodyReadTimeout = limit
	t.Cleanup(func() { bodyReadTimeout = old })
}

func dialGate(t *testing.T, g http.Handler) net.Conn {
	t.Helper()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestABodyThatNeverArrivesEndsTheConnection(t *testing.T) {
	shortBodies(t, 300*time.Millisecond)
	cookie := "Cookie: " + signedIn(t).String() + "\r\n"
	const json = "Content-Type: application/json\r\n"
	for name, c := range map[string]struct{ head, start, status string }{
		"unknown address":          {"POST /nowhere HTTP/1.1\r\n", "", "404"},
		"unknown address, chunked": {"POST /nowhere HTTP/1.1\r\nTransfer-Encoding: chunked\r\n", "5\r\nab", "404"},
		"wrong method":             {"DELETE /api/auth/otp/status HTTP/1.1\r\n", "", "405"},
		"double slash":             {"GET //api//routes HTTP/1.1\r\n", "", "308"},
		"options":                  {"OPTIONS /login HTTP/1.1\r\n", "", "200"},
		"nobody":                   {"POST /api/settings/theme HTTP/1.1\r\n" + json, `{"a":`, "408"},
		"signed in":                {"POST /api/settings/theme HTTP/1.1\r\n" + json + cookie, `{"a":`, "408"},
		"form":                     {"POST /login HTTP/1.1\r\nContent-Type: application/x-www-form-urlencoded\r\n", "a=", "408"},
		"after the first part":     {"POST /api/settings/theme HTTP/1.1\r\n" + json, `{"a":"` + strings.Repeat("x", maxGoBytes+100), "403"},
		"a page":                   {"GET /login HTTP/1.1\r\n", "", "408"},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := unitGate(t, authed, nil)
			conn := dialGate(t, g)
			head := c.head + "Host: tm\r\n"
			if !strings.Contains(head, "chunked") {
				head += "Content-Length: 200000\r\n"
			}
			io.WriteString(conn, head+"\r\n"+c.start)
			began := time.Now()
			conn.SetReadDeadline(began.Add(5 * time.Second))
			answer, err := io.ReadAll(conn)
			if err != nil {
				t.Fatalf("still open after %s: %v %.80q", time.Since(began), err, answer)
			}
			if !bytes.HasPrefix(answer, []byte("HTTP/1.1 "+c.status)) || bytes.Count(answer, []byte("HTTP/1.1 ")) != 1 {
				t.Errorf("answer %.200q", answer)
			}
		})
	}
}

func TestDripsDoNotKeepABodyOpen(t *testing.T) {
	shortBodies(t, 300*time.Millisecond)
	for _, address := range []string{"/nowhere", "/api/settings/theme"} {
		g, _ := unitGate(t, authed, nil)
		conn := dialGate(t, g)
		io.WriteString(conn, "POST "+address+" HTTP/1.1\r\nHost: tm\r\nContent-Length: 100000\r\n\r\n")
		began, closed := time.Now(), make(chan struct{})
		go func() {
			io.Copy(io.Discard, conn)
			close(closed)
		}()
	drip:
		for {
			select {
			case <-closed:
				break drip
			case <-time.After(20 * time.Millisecond):
				conn.Write([]byte("x"))
			}
			if time.Since(began) > 5*time.Second {
				t.Fatalf("%s: a byte now and then keeps the connection", address)
			}
		}
	}
}

type longAnswer struct {
	stubHandler
	takes time.Duration
	ended error
}

func (h *longAnswer) Serve(c *Call) Reply {
	select {
	case <-c.Request().Context().Done():
		h.ended = c.Request().Context().Err()
	case <-time.After(h.takes):
	}
	return Reply{Status: 200, Ctype: "text/plain", Body: []byte("done")}
}

type slowStream struct{ left int }

func (s *slowStream) Read(p []byte) (int, error) {
	time.Sleep(50 * time.Millisecond)
	if s.left--; s.left < 0 {
		return 0, io.EOF
	}
	p[0] = 'x'
	return 1, nil
}

type streaming struct{ stubHandler }

func (*streaming) Serve(*Call) Reply {
	return Reply{Status: 200, Ctype: "text/plain", Stream: &Stream{Body: &slowStream{left: 20}, Size: 20}}
}

func TestLongAnswersOutliveTheLimitOfTheBody(t *testing.T) {
	shortBodies(t, 200*time.Millisecond)
	for _, body := range []string{"", `{"a":1}`} {
		for name, h := range map[string]Handler{"slow": &longAnswer{takes: time.Second}, "stream": &streaming{}} {
			g, _ := handlerGate(t, h)
			srv := httptest.NewServer(g)
			for range 2 {
				r, _ := http.NewRequest("GET", srv.URL+"/api/auth/otp/status", strings.NewReader(body))
				r.AddCookie(signedIn(t))
				resp, err := srv.Client().Do(r)
				if err != nil {
					t.Fatalf("%s %q: %v", name, body, err)
				}
				got, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if want := map[string]string{"slow": "done", "stream": strings.Repeat("x", 20)}[name]; resp.StatusCode != 200 || err != nil || string(got) != want {
					t.Errorf("%s %q: %d %q %v", name, body, resp.StatusCode, got, err)
				}
				if slow, is := h.(*longAnswer); is && slow.ended != nil {
					t.Errorf("%q: the request was cancelled: %v", body, slow.ended)
				}
			}
			srv.Close()
		}
	}
}

func TestABodyReadTwiceLeavesTheAnswerItsTime(t *testing.T) {
	shortBodies(t, 200*time.Millisecond)
	g, _ := unitGate(t, authed, nil)
	h := &longAnswer{takes: time.Second}
	g.handlers["api_save_theme"] = h
	srv := httptest.NewServer(g)
	defer srv.Close()
	r, _ := http.NewRequest("POST", srv.URL+"/api/settings/theme", strings.NewReader(`{"a":1}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", "tok")
	r.AddCookie(signedIn(t))
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || h.ended != nil {
		t.Errorf("%d, the request ended early: %v", resp.StatusCode, h.ended)
	}
}

func TestASlowUploadHasTheWholeLimitForEachPart(t *testing.T) {
	shortBodies(t, time.Second)
	h := &largeHandler{limit: 256 << 10}
	g, _ := handlerGate(t, h)
	srv := httptest.NewServer(g)
	defer srv.Close()
	body, write := io.Pipe()
	go func() {
		part := bytes.Repeat([]byte("x"), 50<<10)
		for range 4 {
			time.Sleep(350 * time.Millisecond)
			write.Write(part)
		}
		write.Close()
	}()
	r, _ := http.NewRequest("GET", srv.URL+"/api/auth/otp/status", body)
	r.ContentLength = 200 << 10
	r.AddCookie(signedIn(t))
	resp, err := srv.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || h.got != 200<<10 {
		t.Errorf("%d with %d bytes", resp.StatusCode, h.got)
	}
}
