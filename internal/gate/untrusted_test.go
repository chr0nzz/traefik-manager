package gate

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"strings"
	"testing"
)

func TestNarrowDefaultTrustsLoopbackAndDockerOnly(t *testing.T) {
	tp := parseTrusted("", TrustedDefaultNarrow)
	for _, h := range []string{"127.0.0.1", "::1", "172.18.0.2", "172.31.255.1", "::ffff:172.18.0.2"} {
		if !tp.contains(h) {
			t.Errorf("%s should be trusted by the narrow default", h)
		}
	}
	for _, h := range []string{"10.0.0.5", "192.168.1.5", "100.101.102.103", "fd00::5", "fe80::1", "203.0.113.9"} {
		if tp.contains(h) {
			t.Errorf("%s should not be trusted by the narrow default", h)
		}
	}
}

func TestV1DefaultKeepsTheV1Ranges(t *testing.T) {
	for _, mode := range []string{TrustedDefaultV1, "", "other"} {
		tp := parseTrusted("", mode)
		for _, h := range []string{"127.0.0.1", "::1", "172.18.0.2", "10.0.0.5", "192.168.1.5", "100.101.102.103", "fd00::5", "fe80::1"} {
			if !tp.contains(h) {
				t.Errorf("mode %q: %s should be trusted", mode, h)
			}
		}
		if tp.contains("203.0.113.9") || tp.contains("2001:db8::1") {
			t.Errorf("mode %q trusts a public address", mode)
		}
	}
	if tp := parseTrusted("203.0.113.9", TrustedDefaultV1); tp.contains("10.0.0.5") || !tp.contains("203.0.113.9") {
		t.Fatal("TRUSTED_PROXIES does not win over the default")
	}
}

func TestUntrustedForwardingIsReportedOnce(t *testing.T) {
	var buf bytes.Buffer
	g := &Gate{trusted: parseTrusted("", TrustedDefaultNarrow), hops: 1, warn: log.New(&buf, "", 0)}
	req := func(peer string, h ...string) *http.Request {
		r := &http.Request{RemoteAddr: peer + ":40000", Header: http.Header{}}
		for i := 0; i+1 < len(h); i += 2 {
			r.Header.Set(h[i], h[i+1])
		}
		return r
	}
	g.noteUntrustedPeer(req("192.168.1.5"))
	g.noteUntrustedPeer(req("172.18.0.2", "X-Forwarded-For", "1.2.3.4"))
	g.noteUntrustedPeer(req("192.168.1.5", "X-Forwarded-Proto", "https"))
	g.noteUntrustedPeer(req("192.168.1.6", "X-Forwarded-Host", "x"))
	line := func(h string) string {
		return "Forwarding headers from " + h + " were ignored because it is not in TRUSTED_PROXIES. If it is your reverse proxy, add its address to TRUSTED_PROXIES\n"
	}
	if want := line("192.168.1.5") + line("192.168.1.6"); buf.String() != want {
		t.Fatalf("got %q", buf.String())
	}
	for i := 0; i < 20; i++ {
		g.noteUntrustedPeer(req(fmt.Sprintf("10.9.9.%d", i), "X-Forwarded-For", "1.2.3.4"))
	}
	if n := strings.Count(buf.String(), "\n"); n != untrustedPeerReports {
		t.Fatalf("%d reports, want %d", n, untrustedPeerReports)
	}
}

func TestNewUsesTheDecidedDefault(t *testing.T) {
	for mode, want := range map[string]bool{TrustedDefaultNarrow: false, TrustedDefaultV1: true, "": true} {
		g, err := New(Config{AppDir: t.TempDir(), SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
			Getenv: func(string) string { return "" }, TrustedDefault: mode})
		if err != nil {
			t.Fatal(err)
		}
		if got := g.trusted.contains("192.168.1.5"); got != want {
			t.Errorf("mode %q: LAN peer trusted %v", mode, got)
		}
	}
	g, _ := New(Config{AppDir: t.TempDir(), SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
		Getenv: func(k string) string { return map[string]string{"TRUSTED_PROXIES": "192.168.1.5"}[k] }, TrustedDefault: TrustedDefaultNarrow})
	if !g.trusted.contains("192.168.1.5") || g.trusted.contains("172.18.0.2") {
		t.Fatal("TRUSTED_PROXIES does not win")
	}
}
