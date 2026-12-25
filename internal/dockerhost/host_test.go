package dockerhost

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func from(env map[string]string) func(string) string { return func(k string) string { return env[k] } }

var (
	noTLS   = from(nil)
	withTLS = from(map[string]string{"DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": "/certs"})
)

func TestHostForms(t *testing.T) {
	system, custom := tlsSetup{}, tlsSetup{on: true, verify: true}
	for raw, want := range map[string]Endpoint{
		"":                                    {Socket: DefaultSocket, Base: "http://localhost"},
		"unix://":                             {Socket: DefaultSocket, Base: "http://localhost"},
		"unix:///run/podman/podman.sock":      {Socket: "/run/podman/podman.sock", Base: "http://localhost"},
		" unix:///a/d.sock ":                  {Socket: "/a/d.sock", Base: "http://localhost"},
		"unix://var/run/docker.sock":          {Socket: "/var/run/docker.sock", Base: "http://localhost"},
		"http+unix:///a/d.sock":               {Socket: "/a/d.sock", Base: "http://localhost"},
		"tcp://socket-proxy:2375":             {Base: "http://socket-proxy:2375"},
		"TCP://socket-proxy:2375/":            {Base: "http://socket-proxy:2375"},
		"http://10.0.0.1:2375/docker":         {Base: "http://10.0.0.1:2375/docker"},
		"tcp://[::1]:2375":                    {Base: "http://[::1]:2375"},
		"  tcp://docker_proxy.internal:2375 ": {Base: "http://docker_proxy.internal:2375"},
		"https://h:2376":                      {Base: "https://h:2376", tls: system},
		"https://h:2376/docker/":              {Base: "https://h:2376/docker", tls: system},
		"docker-proxy:2375":                   {Base: "http://docker-proxy:2375"},
		"dockerproxy:2375":                    {Base: "http://dockerproxy:2375"},
		"10.0.0.1:2375":                       {Base: "http://10.0.0.1:2375"},
		"[::1]:2375":                          {Base: "http://[::1]:2375"},
	} {
		if got, err := Parse(raw, noTLS); err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", raw, got, err, want)
		}
		if got, err := parseDirect(raw, noTLS); err != nil || got != want {
			t.Errorf("agent %q: %+v %v, want %+v", raw, got, err, want)
		}
	}
	for raw, want := range map[string]Endpoint{
		"":                  {Socket: DefaultSocket, Base: "http://localhost"},
		"unix:///a/d.sock":  {Socket: "/a/d.sock", Base: "http://localhost"},
		"tcp://h:2376":      {Base: "https://h:2376", tls: custom},
		"h.lan:2376":        {Base: "https://h.lan:2376", tls: custom},
		"https://h:2376":    {Base: "https://h:2376", tls: custom},
		"http://h:2375":     {Base: "http://h:2375"},
		"tcp://[::1]:2376/": {Base: "https://[::1]:2376", tls: custom},
	} {
		if got, err := Parse(raw, withTLS); err != nil || got != want {
			t.Errorf("TLS %q: %+v %v, want %+v", raw, got, err, want)
		}
	}
	for _, raw := range []string{" ", "ssh://u@h", "npipe:////./pipe/x", "tcp://h", "https://h", "tcp://h:0", "tcp://h:99999", "tcp://u:p@h:1", "tcp://u@h:1",
		"tcp://h:1/?q", "tcp://h:1/../x", "tcp://h:1/a/..", "unix:///", "unix:///a?b", "fd://", "tcp://:2375", "2375", "h", "u@h:1"} {
		if _, err := Parse(raw, noTLS); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q read by Go", raw)
		}
	}
}

func TestDirectReadsWhatTheAgentAlwaysRead(t *testing.T) {
	for raw, want := range map[string]Endpoint{
		" ":                          {Socket: DefaultSocket, Base: "http://localhost"},
		"tcp://h":                    {Base: "http://h"},
		"https://docker.example.com": {Base: "https://docker.example.com"},
		"http://user:pass@h:2375":    {Base: "http://user:pass@h:2375"},
		"h//":                        {Base: "http://h"},
		"unix:///a?b:c":              {Socket: "/a?b:c", Base: "http://localhost"},
		"unix://@tm":                 {Socket: "@tm", Base: "http://localhost"},
	} {
		if got, err := parseDirect(raw, noTLS); err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", raw, got, err, want)
		}
	}
	for raw, want := range map[string]error{"ssh://u@h": errSSH, "SSH://h": errSSH, "fd://": errScheme, "npipe:////./pipe/x": errScheme,
		"tcp://[bad": errAddress, "tcp://": errAddress, "tcp://h:1/?q": errAddress, "tcp://h:99999": errAddress, "tcp://h:0": errAddress, "tcp://h#x": errAddress} {
		if got, err := OpenDirect(DirectOptions{Host: raw, Getenv: noTLS}); !errors.Is(err, want) || got != nil {
			t.Errorf("%q: %v, want %v", raw, err, want)
		}
	}
}

func TestDirectSendsExactlyWhatTheOldAgentSent(t *testing.T) {
	var headers http.Header
	f := &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){
		"GET /containers/a%2F..%2Fb/json": func(w http.ResponseWriter, r *http.Request) { headers = r.Header; w.WriteHeader(200) },
		"POST /containers/edge/restart":   say(204, ""), "GET /containers/json": say(200, "<html>")}}
	host := strings.Replace(overTCP(t, f), "tcp://", "tcp://user:made-up@", 1)
	d, err := OpenDirect(DirectOptions{Host: host, Getenv: noTLS, UserAgent: "traefik-manager-agent/x"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := context.Background()
	if code, err := d.Inspect(ctx, "a/../b"); code != 200 || err != nil {
		t.Errorf("inspect %d %v", code, err)
	}
	if code, err := d.Restart(ctx, "edge"); code != 204 || err != nil {
		t.Errorf("restart %d %v", code, err)
	}
	if !d.ListAllowed(ctx) {
		t.Error("list refused")
	}
	if want := "GET /containers/a%2F..%2Fb/json\nPOST /containers/edge/restart?t=10\nGET /containers/json?limit=1"; strings.Join(f.requests(), "\n") != want {
		t.Errorf("asked\n%s", strings.Join(f.requests(), "\n"))
	}
	if headers.Get("User-Agent") != "traefik-manager-agent/x" || headers.Get("Authorization") == "" {
		t.Errorf("%v", headers)
	}
	for _, name := range []string{"", ".", ".."} {
		if _, err := d.Restart(ctx, name); err == nil {
			t.Errorf("%q accepted", name)
		}
		if _, err := d.Inspect(ctx, name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
	if len(f.requests()) != 3 {
		t.Errorf("a refused name was sent: %v", f.requests())
	}
}

func TestDirectFollowsNoRedirect(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer other.Close()
	f := &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){"POST /containers/x/restart": func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}}}
	d, _ := OpenDirect(DirectOptions{Host: overTCP(t, f), Getenv: noTLS})
	defer d.Close()
	if code, err := d.Restart(context.Background(), "x"); code != 307 || err != nil || hits != 0 {
		t.Fatalf("%d %v, followed %d times", code, err, hits)
	}
}

func TestDirectUsesTheProxyOnlyForTCP(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.String())
		w.WriteHeader(200)
	}))
	defer proxy.Close()
	pick := func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }
	d, _ := OpenDirect(DirectOptions{Host: "tcp://docker.test:2375", Getenv: noTLS, Proxy: pick})
	defer d.Close()
	if code, err := d.Inspect(context.Background(), "x"); code != 200 || err != nil || len(asked) != 1 || asked[0] != "http://docker.test:2375/containers/x/json" {
		t.Fatalf("%d %v %v", code, err, asked)
	}
	f := &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){"GET /containers/x/json": say(200, "{}")}}
	s, _ := OpenDirect(DirectOptions{Host: overSocket(t, f), Getenv: noTLS, Proxy: pick})
	defer s.Close()
	if code, err := s.Inspect(context.Background(), "x"); code != 200 || err != nil || len(asked) != 1 || strings.Join(f.requests(), " ") != "GET /containers/x/json" {
		t.Fatalf("a socket went through the proxy: %d %v %v %v", code, err, asked, f.requests())
	}
}

func TestDirectReasonsAreShortAndHideCredentials(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	d, _ := OpenDirect(DirectOptions{Host: "tcp://user:made-up@" + addr, Getenv: noTLS})
	defer d.Close()
	_, err := d.Inspect(context.Background(), "x")
	if err == nil || d.Reason(err) != "connection refused" || strings.Contains(err.Error(), "made-up") {
		t.Fatalf("%v", err)
	}
	missing, _ := OpenDirect(DirectOptions{Host: "unix:///nonexistent/d.sock", Getenv: noTLS})
	defer missing.Close()
	_, err = missing.Inspect(context.Background(), "x")
	if got := missing.Reason(err); got != "dial unix /nonexistent/d.sock: connect: no such file or directory" {
		t.Fatalf("%q", got)
	}
}

func TestSmallQuestions(t *testing.T) {
	for host, want := range map[string]bool{"": false, " ": false, "unix:///a": false, "tcp://h:1": true, "h:1": true, "https://h": true} {
		if UsesTCP(host) != want {
			t.Errorf("UsesTCP(%q)", host)
		}
	}
	onlyFolder := from(map[string]string{"DOCKER_CERT_PATH": "/c"})
	if Unverified("tcp://h:1", noTLS) || Unverified("tcp://h:1", withTLS) || Unverified("https://h:1", onlyFolder) || Unverified("http://h:1", onlyFolder) || !Unverified("tcp://h:1", onlyFolder) {
		t.Error("Unverified")
	}
}

type fakeDocker struct {
	mu      sync.Mutex
	seen    []string
	answers map[string]func(http.ResponseWriter, *http.Request)
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.RequestURI)
	f.mu.Unlock()
	if h := f.answers[r.Method+" "+r.URL.EscapedPath()]; h != nil {
		h(w, r)
		return
	}
	w.WriteHeader(http.StatusForbidden)
}

func (f *fakeDocker) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.seen...)
}

func say(code int, body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		if code != http.StatusNoContent {
			io.WriteString(w, body)
		}
	}
}

func overTCP(t *testing.T, f *fakeDocker) string {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return "tcp://" + srv.Listener.Addr().String()
}

func overSocket(t *testing.T, f *fakeDocker) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "tmd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(f)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return "unix://" + path
}
