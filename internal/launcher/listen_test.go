package launcher

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serveOn(t *testing.T, network, address string, h http.Handler) *http.Client {
	t.Helper()
	ln, err := listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	addr := ln.Addr().String()
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
}

func get(t *testing.T, c *http.Client, xff string) string {
	t.Helper()
	req, _ := http.NewRequest("GET", "http://tm/", nil)
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestUnixSocketPeerIsLoopback(t *testing.T) {
	dir, err := os.MkdirTemp("", "tmsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "tm.sock")
	old, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	old.Close()
	c := serveOn(t, "unix", sock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.RemoteAddr)
	}))
	if got := get(t, c, ""); got != "127.0.0.1:0" {
		t.Fatalf("unix peer %q, want 127.0.0.1:0", got)
	}
}

func TestTCPPeerIsUnchanged(t *testing.T) {
	c := serveOn(t, "tcp", "127.0.0.1:0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.RemoteAddr)
	}))
	if got := get(t, c, ""); got == "127.0.0.1:0" {
		t.Fatalf("tcp peer port lost: %q", got)
	}
}

func TestOnlyASocketMakesRoom(t *testing.T) {
	dir, err := os.MkdirTemp("", "tmsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	target := filepath.Join(dir, "target.sock")
	old, err := net.Listen("unix", target)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	for name, make := range map[string]func(string) error{
		"file":           func(p string) error { return os.WriteFile(p, []byte("keep"), 0o600) },
		"folder":         func(p string) error { return os.Mkdir(p, 0o700) },
		"link to a file": func(p string) error { return os.Symlink(filepath.Join(dir, "file"), p) },
		"link to socket": func(p string) error { return os.Symlink(target, p) },
		"link to none":   func(p string) error { return os.Symlink(filepath.Join(dir, "none"), p) },
	} {
		path := filepath.Join(dir, name)
		if err := make(path); err != nil {
			t.Fatal(err)
		}
		before, _ := os.Lstat(path)
		ln, err := listen("unix", path)
		if err == nil {
			ln.Close()
			t.Errorf("%s: a listener took its place", name)
			continue
		}
		after, gone := os.Lstat(path)
		if gone != nil || !os.SameFile(before, after) || !strings.Contains(err.Error(), "is not a socket") || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: %v, left %v", name, err, gone)
		}
	}
	if _, err := os.Lstat(target); err != nil {
		t.Errorf("the socket behind a link is gone: %v", err)
	}
}

func TestAClosedListenerLeavesWhatTookItsPlace(t *testing.T) {
	dir, err := os.MkdirTemp("", "tmsock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "tm.sock")
	ln, err := listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(sock)
	os.WriteFile(sock, []byte("keep"), 0o600)
	ln.Close()
	if got, err := os.ReadFile(sock); string(got) != "keep" || err != nil || removeSocket(sock) == nil {
		t.Errorf("%q %v", got, err)
	}
}
