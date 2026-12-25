package launcher

import (
	"bytes"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestTheServerEndsRequestsWithoutTheirBody(t *testing.T) {
	old := requestTime
	requestTime = 300 * time.Millisecond
	t.Cleanup(func() { requestTime = old })
	srv := newServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/long" {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second):
			}
		}
		io.WriteString(w, "answer")
	}), log.New(io.Discard, "", 0))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	defer srv.Close()
	for _, line := range []string{"OPTIONS * HTTP/1.1", "POST /x HTTP/1.1", "GET /x HTTP/1.1"} {
		conn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(conn, line+"\r\nHost: tm\r\nContent-Length: 1000\r\n\r\nab")
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if got, err := io.ReadAll(conn); err != nil || !bytes.HasPrefix(got, []byte("HTTP/1.1 200")) {
			t.Errorf("%s: %v %.80q", line, err, got)
		}
		conn.Close()
	}
	for _, body := range []string{"", "ab"} {
		resp, err := http.Post("http://"+ln.Addr().String()+"/long", "text/plain", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(got) != "answer" || err != nil {
			t.Errorf("a long answer to %q: %q %v", body, got, err)
		}
	}
}
