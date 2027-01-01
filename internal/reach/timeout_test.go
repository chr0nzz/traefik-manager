package reach

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func slowServer(t *testing.T, wait time.Duration) *httptest.Server {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(wait):
		case <-done:
			return
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(func() {
		close(done)
		srv.Close()
	})
	return srv
}

func TestSendWaitsForHeadersUpToTheRequestTimeout(t *testing.T) {
	cases := []struct {
		name string
		wait time.Duration
		ok   bool
	}{
		{"7s", 7 * time.Second, true},
		{"16s", 16 * time.Second, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := slowServer(t, tc.wait)
			g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
			start := time.Now()
			resp, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL + "/api/configs", Timeout: 15 * time.Second, Open: true})
			took := time.Since(start)
			if tc.ok && (err != nil || resp.Status != 204) {
				t.Fatalf("answer after %s refused: %v %v", tc.wait, resp, err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("answer after %s accepted", tc.wait)
			}
			if !tc.ok && (took < 15*time.Second || took > 16*time.Second) {
				t.Fatalf("gave up after %s, want 15s", took)
			}
		})
	}
}

func TestDialTimeoutFollowsTheRequest(t *testing.T) {
	ctx := context.WithValue(context.Background(), dialTimeoutKey{}, 15*time.Second)
	if d := withTimeout(ctx, &net.Dialer{Timeout: Timeout}); d.Timeout != 15*time.Second {
		t.Fatalf("dial timeout %s", d.Timeout)
	}
	if d := withTimeout(context.Background(), &net.Dialer{Timeout: time.Second}); d.Timeout != Timeout {
		t.Fatalf("default dial timeout %s", d.Timeout)
	}
	g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
	for _, open := range []bool{false, true} {
		tr := g.clientFor(false, open, false, false, false, 15*time.Second).Transport.(*http.Transport)
		if tr.ResponseHeaderTimeout != 15*time.Second || tr.TLSHandshakeTimeout != 15*time.Second {
			t.Fatalf("open %v: header %s, handshake %s", open, tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout)
		}
	}
	if g.clientFor(false, false, false, false, false, Timeout) != g.Client {
		t.Fatal("default request does not use the base client")
	}
}

func TestSendPassesTheTimeoutToTheDialer(t *testing.T) {
	var seen []time.Duration
	tr := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		seen = append(seen, dialTimeout(ctx))
		return nil, errors.New("no dial")
	}}
	g := &HTTPGetter{Client: &http.Client{Transport: tr}}
	for _, open := range []bool{false, true} {
		g.Send(context.Background(), &Request{Method: "GET", URL: "http://127.0.0.1:9/x", Timeout: 15 * time.Second, Open: open})
	}
	if len(seen) != 1 || seen[0] != 15*time.Second {
		t.Fatalf("guarded dial saw %v", seen)
	}
}

func TestSendKeepsTheOverallCap(t *testing.T) {
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		for range 40 {
			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
			}
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
		}
	}))
	defer srv.Close()
	defer close(done)
	g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
	start := time.Now()
	_, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, Timeout: time.Second, Open: true})
	if took := time.Since(start); err == nil || took > 3*time.Second {
		t.Fatalf("slow body: %v after %s", err, took)
	}
}
