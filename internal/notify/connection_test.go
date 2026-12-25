package notify

import (
	"bufio"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestEveryMessageUsesItsOwnConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var answered atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				in := bufio.NewReader(conn)
				read := func() bool {
					req, err := http.ReadRequest(in)
					if err != nil {
						return false
					}
					defer req.Body.Close()
					for b := make([]byte, 512); err == nil; {
						_, err = req.Body.Read(b)
					}
					return true
				}
				if !read() {
					return
				}
				answered.Add(1)
				conn.Write([]byte("HTTP/1.1 200 OK\r\nContent-Length: 2\r\nContent-Type: application/json\r\n\r\n{}"))
				read()
			}()
		}
	}()
	s := NewSender()
	c := yamlrt.Map{{Key: "kind", Value: "gotify"}, {Key: "url", Value: "http://" + ln.Addr().String()}, {Key: "token", Value: "made-up"}}
	for i := range 3 {
		if ok, detail := s.Send(c, "info", DefaultTitle, "hello", "now"); !ok || strings.Contains(detail, "closed") {
			t.Errorf("message %d: %v %s", i, ok, detail)
		}
	}
	if n := answered.Load(); n != 3 {
		t.Errorf("%d connections", n)
	}
}
