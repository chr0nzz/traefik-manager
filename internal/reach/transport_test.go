package reach

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

func noEnv(string) string { return "" }

func TestDialRefusesBlockedAddresses(t *testing.T) {
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for _, target := range []string{"http://169.254.169.254/latest", "http://[::1]:1/", "http://0.0.0.0:1/", "http://224.0.0.1/"} {
		_, err := g.Get(context.Background(), target)
		if Kind(err) != "blocked" {
			t.Errorf("%s: %v (kind %q), want blocked", target, err, Kind(err))
		}
	}
}

func TestGetterKeepsRedirectsAndReason(t *testing.T) {
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		if r.URL.Path == "/moved" {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(302)
			return
		}
		w.WriteHeader(502)
		w.Write([]byte("down"))
	}))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	r, err := g.Get(context.Background(), srv.URL+"/moved")
	if err != nil || r.Status != 302 || r.Location != "/elsewhere" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = g.Get(context.Background(), srv.URL+"/x")
	if err != nil || r.Status != 502 || r.Reason != "Bad Gateway" || string(r.Body) != "down" {
		t.Fatalf("%+v %v", r, err)
	}
	if ua != version.UserAgent() {
		t.Errorf("user agent %q", ua)
	}
	if got := HTTPError(r); got != "502 Server Error: Bad Gateway for url: "+srv.URL+"/x" {
		t.Errorf("%q", got)
	}
	if HTTPError(&Response{Status: 302}) != "" || HTTPError(&Response{Status: 404, Reason: "Not Found", URL: "u"}) != "404 Client Error: Not Found for url: u" {
		t.Error("HTTPError ranges")
	}
}

func TestBodyIsCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, MaxBody+10))
	}))
	defer srv.Close()
	if _, err := (&HTTPGetter{Client: NewHTTPClient(noEnv)}).Get(context.Background(), srv.URL); err == nil {
		t.Fatal("no error for a huge body")
	}
}

func TestFailureKinds(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	if _, err := g.Get(context.Background(), "http://"+addr+"/"); Kind(err) != "refused" {
		t.Errorf("closed port: %v kind %q", err, Kind(err))
	}
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	_, err := g.Get(context.Background(), tlsSrv.URL)
	if Kind(err) != "tls" {
		t.Errorf("self-signed: %v kind %q", err, Kind(err))
	}
	text := FailureText(err, tlsSrv.URL, i18n.Null)
	if !strings.HasPrefix(text, "TLS handshake failed (x509: ") {
		t.Errorf("tls text %q", text)
	}
	closer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		c.Close()
	}))
	defer closer.Close()
	if _, err := g.Get(context.Background(), closer.URL); Kind(err) != "closed" {
		t.Errorf("hang up: %v kind %q", err, Kind(err))
	}
	cases := map[string]error{
		"dns":      &net.DNSError{Err: "no such host", Name: "x.invalid", IsNotFound: true},
		"timeout":  &net.DNSError{Err: "timeout", Name: "x", IsTimeout: true},
		"no_route": &net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH},
		"network":  &net.OpError{Op: "dial", Err: syscall.ENETUNREACH},
		"reset":    &net.OpError{Op: "read", Err: syscall.ECONNRESET},
	}
	cases["read_timeout"] = timeoutErr{"net/http: timeout awaiting response headers"}
	cases["timeout"] = context.DeadlineExceeded
	for want, e := range cases {
		if got := Kind(e); got != want {
			t.Errorf("%v: %q, want %q", e, got, want)
		}
	}
	if got := FailureText(cases["dns"], "https://idp.example.test/x", i18n.Null); got != "DNS name idp.example.test does not resolve" {
		t.Errorf("dns text %q", got)
	}
	if got := FailureText(errors.New("odd   failure"), "", i18n.Null); got != "odd failure" {
		t.Errorf("fallback %q", got)
	}
}

type timeoutErr struct{ s string }

func (e timeoutErr) Error() string   { return e.s }
func (e timeoutErr) Timeout() bool   { return true }
func (e timeoutErr) Temporary() bool { return true }

func TestParseStrictRefusesInetAtonForms(t *testing.T) {
	for _, u := range []string{"http://0177.0.0.1", "http://127.1", "http://0x7f.1", "http://2130706433", "http://0x7f000001",
		"http://010.0.0.1", "http://1.2.3", "http://deadbeef", "http://IDP.example.test", "http://idp.example.test.",
		"http://u@idp.example.test", "http://idp.example.test:0", "http://idp.example.test:080", "http://[fe80::1%25eth0]",
		"http://idp.example.test/a%20b", "http://idp.example.test/?q"} {
		if _, ok := ParseStrict(u); ok {
			t.Errorf("%s accepted", u)
		}
	}
	if SSRFOK(context.Background(), fakeDNS{}, "http://[::ffff:169.254.1.1]") {
		t.Error("mapped link-local allowed")
	}
	for _, u := range []string{"http://127.0.0.1", "https://idp.example.test/realm", "http://[2001:db8::1]:8080/x", "http://a1.example.test:65535"} {
		if _, ok := ParseStrict(u); !ok {
			t.Errorf("%s refused", u)
		}
	}
}
