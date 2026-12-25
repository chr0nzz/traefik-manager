package dockerhost

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestAMemoryThatCannotBeUsedMeansTLS(t *testing.T) {
	files := newDockerTLS(t, false).dir
	closed := func(net.Conn, *bufio.Reader) {}
	for name, c := range map[string]struct {
		make   func(path string) error
		plain  bool
		asRoot bool
	}{
		"missing":       {func(string) error { return nil }, true, true},
		"other address": {func(p string) error { return os.WriteFile(p, []byte("10.0.0.1:2376\n[fd00::1]:2376\n"), 0o600) }, true, true},
		"folder":        {func(p string) error { return os.Mkdir(p, 0o755) }, false, true},
		"link": {func(p string) error {
			os.WriteFile(p+"x", []byte("10.0.0.1:2376\n"), 0o600)
			return os.Symlink(p+"x", p)
		}, false, true},
		"link to nowhere": {func(p string) error { return os.Symlink("/nonexistent/x", p) }, false, true},
		"too large":       {func(p string) error { return os.WriteFile(p, bytes.Repeat([]byte("10.0.0.1:2376\n"), 10000), 0o600) }, false, true},
		"empty":           {func(p string) error { return os.WriteFile(p, nil, 0o600) }, false, true},
		"not addresses":   {func(p string) error { return os.WriteFile(p, []byte("10.0.0.1:2376\n\x00\x00\x00"), 0o600) }, false, true},
		"unreadable":      {func(p string) error { return os.WriteFile(p, []byte("10.0.0.1:2376\n"), 0) }, false, false},
	} {
		if !c.asRoot && os.Geteuid() == 0 {
			continue
		}
		for vars, env := range map[string][]string{"files": {"DOCKER_CERT_PATH=" + files}, "no files": {"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent"}} {
			var posts atomic.Int32
			var logs bytes.Buffer
			past := &Past{Path: filepath.Join(t.TempDir(), PastFile), Log: log.New(&logs, "", 0)}
			if err := c.make(past.Path); err != nil {
				t.Fatal(err)
			}
			d := direct(t, "tcp://"+listen(t, plainAnd(closed, &posts)), past, env...)
			both(d)
			_, restart, err := both(d)
			if c.plain != (restart == 204 && err == nil) || c.plain != (posts.Load() == 2) {
				t.Errorf("%s, %s: %d %v, %d restarts", name, vars, restart, err, posts.Load())
			}
			if !c.plain && (strings.Count(logs.String(), "cannot be used") != 1 || !strings.Contains(d.Reason(err), PastFile)) {
				t.Errorf("%s, %s: %q, log %q", name, vars, d.Reason(err), logs.String())
			}
		}
	}
}

func TestABrokenMemoryStaysAndTLSGoesOn(t *testing.T) {
	d := newDockerTLS(t, true)
	past := &Past{Path: filepath.Join(t.TempDir(), PastFile)}
	os.WriteFile(past.Path, []byte("???\n"), 0o600)
	if inspect, restart, err := both(direct(t, "tcp://"+d.address, past, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+d.dir)); inspect != 200 || restart != 204 || err != nil {
		t.Fatalf("%d %d %v", inspect, restart, err)
	}
	if got := string(read(t, past.Path)); got != "???\n" {
		t.Errorf("%q", got)
	}
}

func TestTheNameOfTheHostIsComparedInLowerCase(t *testing.T) {
	var posts atomic.Int32
	address := listen(t, plainAnd(func(net.Conn, *bufio.Reader) {}, &posts))
	_, port, _ := net.SplitHostPort(address)
	for _, c := range [][2]string{{"LocalHost:" + port, "localhost:" + port}, {"localhost:" + port, "LOCALHOST:" + port}} {
		past := &Past{Path: filepath.Join(t.TempDir(), PastFile)}
		os.WriteFile(past.Path, []byte(c[0]+"\n"), 0o600)
		if _, _, err := both(direct(t, "tcp://"+c[1], past, "DOCKER_CERT_PATH="+newDockerTLS(t, false).dir)); err == nil || posts.Load() != 0 {
			t.Errorf("%v: %v, %d restarts", c, err, posts.Load())
		}
	}
}

func TestNothingIsSentAgainAfterAHandshake(t *testing.T) {
	d := newDockerTLS(t, false)
	pair := d.srv.TLS.Certificates
	for name, version := range map[string]uint16{"TLS 1.2": tls.VersionTLS12, "TLS 1.3": tls.VersionTLS13} {
		for ending, end := range map[string]func(net.Conn){"closed": func(net.Conn) {}, "reset": func(c net.Conn) { c.(*net.TCPConn).SetLinger(0) },
			"half an answer": func(net.Conn) {}} {
			var mu sync.Mutex
			var got []string
			address := listen(t, func(c net.Conn) {
				r := bufio.NewReader(c)
				note := func(kind string, req *http.Request) {
					mu.Lock()
					defer mu.Unlock()
					got = append(got, kind+" "+req.Method+" "+req.Header.Get("Authorization"))
				}
				if first, err := r.Peek(1); err != nil || first[0] != 0x16 {
					if req, err := http.ReadRequest(r); err == nil {
						note("plain", req)
						io.WriteString(c, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
					}
					return
				}
				s := tls.Server(peeked{c, r}, &tls.Config{Certificates: pair, MinVersion: version, MaxVersion: version})
				if req, err := http.ReadRequest(bufio.NewReader(s)); err == nil {
					note("TLS", req)
				}
				if ending == "half an answer" {
					io.WriteString(s, "HTTP/1.1 2")
				}
				end(c)
			})
			past := &Past{Path: filepath.Join(t.TempDir(), PastFile)}
			conn := direct(t, "tcp://user:secret@"+address, past, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+d.dir)
			code, err := conn.Restart(t.Context(), "x")
			mu.Lock()
			login := "Basic " + base64.StdEncoding.EncodeToString([]byte("user:secret"))
			if err == nil || strings.Contains(conn.Reason(err), "answers without it") || strings.Join(got, ", ") != "TLS POST "+login {
				t.Errorf("%s, %s: %d %v, sent %q", name, ending, code, err, got)
			}
			mu.Unlock()
			if b, _ := os.ReadFile(past.Path); !strings.Contains(string(b), address) || strings.Contains(string(b), "secret") {
				t.Errorf("%s, %s: remembered %q", name, ending, b)
			}
		}
	}
}
