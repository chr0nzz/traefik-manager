package reach

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type hangUp struct {
	ln net.Listener

	mu    sync.Mutex
	conns int
	seen  []string
	lost  []string
}

func newHangUp(t *testing.T) *hangUp {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &hangUp{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go h.serve(c)
		}
	}()
	return h
}

func (h *hangUp) serve(c net.Conn) {
	defer c.Close()
	h.mu.Lock()
	h.conns++
	h.mu.Unlock()
	r := bufio.NewReader(c)
	for i := 0; ; i++ {
		req, err := http.ReadRequest(r)
		if err != nil {
			return
		}
		body, _ := io.ReadAll(req.Body)
		h.mu.Lock()
		line := req.Method + " " + string(body)
		if i > 0 {
			h.lost = append(h.lost, line)
			h.mu.Unlock()
			return
		}
		h.seen = append(h.seen, line)
		h.mu.Unlock()
		fmt.Fprint(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nok")
	}
}

func TestWritesNeverUseAConnectionThatIsBeingClosed(t *testing.T) {
	for _, open := range []bool{true, false} {
		for _, wait := range []time.Duration{0, 15 * time.Second} {
			for _, method := range []string{"POST", "DELETE", "PUT", "PATCH"} {
				h := newHangUp(t)
				g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
				send := func(method string, body []byte) {
					t.Helper()
					resp, err := g.Send(context.Background(), &Request{Method: method, URL: "http://" + h.ln.Addr().String() + "/", Body: body, Open: open, Timeout: wait})
					if err != nil || resp.Status != 200 {
						t.Errorf("%s, open %v, %s: %v %v", method, open, wait, resp, err)
					}
				}
				for i := range 3 {
					send("GET", nil)
					send(method, fmt.Appendf(nil, "change %d", i))
				}
				h.mu.Lock()
				seen := strings.Join(h.seen, ", ")
				for _, l := range h.lost {
					if !strings.HasPrefix(l, "GET") {
						t.Errorf("%s was lost on a used connection", l)
					}
				}
				for i := range 3 {
					if want := fmt.Sprintf("%s change %d", method, i); strings.Count(seen, want) != 1 {
						t.Errorf("open %v: %q arrived %d times: %s", open, want, strings.Count(seen, want), seen)
					}
				}
				h.mu.Unlock()
			}
		}
	}
}

func TestReadsStillShareAConnection(t *testing.T) {
	conns := map[string]bool{}
	var mu sync.Mutex
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		conns[r.RemoteAddr] = true
		mu.Unlock()
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for range 5 {
		if _, err := g.Send(context.Background(), &Request{Method: "GET", URL: "http://" + ln.Addr().String() + "/", Open: true}); err != nil {
			t.Fatal(err)
		}
	}
	if len(conns) != 1 {
		t.Errorf("%d connections for 5 reads", len(conns))
	}
}

func TestARefusedConnectionIsAskedOnceMore(t *testing.T) {
	for _, always := range []bool{false, true} {
		for _, method := range []string{"GET", "POST", "DELETE"} {
			var mu sync.Mutex
			refused, asked, body := map[string]bool{}, 0, ""
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				asked, body = asked+1, string(b)
				if asked == 1 {
					refused[r.RemoteAddr] = true
				}
				if always || refused[r.RemoteAddr] {
					w.WriteHeader(http.StatusMisdirectedRequest)
				}
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
			got, err := g.Send(context.Background(), &Request{Method: method, URL: srv.URL, Body: []byte("the same body"), Insecure: true})
			want := 200
			if always {
				want = http.StatusMisdirectedRequest
			}
			if err != nil || got.Status != want || asked != 2 || body != "the same body" {
				t.Errorf("always %v, %s: %+v %v after %d tries, %q", always, method, got, err, asked, body)
			}
			srv.Close()
		}
	}
}
