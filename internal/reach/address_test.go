package reach

import (
	"context"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestAddressForms(t *testing.T) {
	for raw, want := range map[string]string{
		"http://a.test":                     "a.test",
		" http://a.test/x":                  "a.test",
		"http://A.Test:8080/X?y=%zz":        "a.test",
		"https://u:p@a.test/":               "a.test",
		"https://u@x:p@s@a.test/":           "a.test",
		"http://[fe80::1%25eth0]:80/":       "fe80::1%eth0",
		"http://[fe80::1%eth0]:80/":         "fe80::1%eth0",
		"http://[::1]":                      "::1",
		"http://b\u00fccher.test/":          "xn--bcher-kva.test",
		"http://a.test.":                    "a.test.",
		"http://a_b":                        "a_b",
		"http://10.0.0.1":                   "10.0.0.1",
		"http://fe.cafe":                    "fe.cafe",
		"http://a.test#x@b.test":            "a.test",
		"http://a.test?x@b.test":            "a.test",
		"http://a.test/x@b.test":            "a.test",
		"HTTP://a.test":                     "",
		"ftp://a.test":                      "",
		"http://":                           "",
		"http:///x":                         "",
		"http://a.test\\@b.test":            "",
		"http://a.test:0":                   "",
		"http://a.test:70000":               "",
		"http://a.test:8x":                  "",
		"http://a..test":                    "",
		"http://a b":                        "",
		"http://127.1":                      "",
		"http://0177.0.0.1":                 "",
		"http://2130706433":                 "",
		"http://0x7f.1":                     "",
		"http://a.0x7f":                     "",
		"http://1.2.3.4.5":                  "",
		"http://127.0.0.1.":                 "",
		"http://[127.0.0.1]":                "",
		"http://[::1":                       "",
		"http://[::1]x":                     "",
		"http://[fe80::1%25e/x]":            "",
		"http://a%2eb.test":                 "",
		"http://a.test%2f@169.254.169.254/": "169.254.169.254",
		"http://\uff11\uff12\uff17.0.0.1":   "127.0.0.1",
		"http://a.test\n.b.test":            "",
		"http://a.test\x00":                 "",
	} {
		if got := HostOf(raw); got != want {
			t.Errorf("%q: host %q, want %q", raw, got, want)
		}
	}
}

func TestALoginCutByASlashIsNeverSent(t *testing.T) {
	for _, raw := range []string{"http://user:pa/hunter2@a.test/", "http://user:pa?hunter2@a.test/"} {
		if dns := (&seenDNS{}); SSRFOK(context.Background(), dns, raw) || len(dns.asked) != 0 {
			t.Errorf("%s: allowed, asked for %v", raw, dns.asked)
		}
	}
}

type seenDNS struct{ asked []string }

func (d *seenDNS) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	d.asked = append(d.asked, host)
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
}

func TestTheCheckedHostIsTheDialledHost(t *testing.T) {
	rng := rand.New(rand.NewSource(92))
	parts := []string{"a.test", "169.254.169.254", "[::1]", "[fe80::1%25eth0]", "B.test", "u", "p", "@", "@", ":", ":80", "/", "/", "?", "#", "%40", "%2f", "%", "\\", "//", ".", "x", "[", "]", "\t", " ", "\u00e9", "0x7f", "1"}
	var dialled string
	stop := errors.New("stop")
	client := &http.Client{Transport: &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		dialled, _, _ = net.SplitHostPort(addr)
		return nil, stop
	}}}
	accepted := 0
	for range 200000 {
		raw := "http://"
		for range 1 + rng.Intn(7) {
			raw += parts[rng.Intn(len(parts))]
		}
		dns := &seenDNS{}
		allowed := SSRFOK(context.Background(), dns, raw)
		if !allowed {
			continue
		}
		accepted++
		dialled = ""
		req, err := (&Request{Method: "GET", URL: raw}).Prepare()
		if err != nil {
			continue
		}
		client.Do(req)
		if len(dns.asked) != 1 || !strings.EqualFold(dialled, dns.asked[0]) {
			t.Fatalf("%q: checked %v, dialled %q", raw, dns.asked, dialled)
		}
		if a, err := netip.ParseAddr(dialled); err == nil && Blocked(a) {
			t.Fatalf("%q reaches %s", raw, dialled)
		}
	}
	if accepted < 20000 {
		t.Fatalf("only %d addresses accepted", accepted)
	}
}

func TestTheLoginOfAnAddressStaysOutOfTexts(t *testing.T) {
	for _, raw := range []string{"http://user:hunter2@169.254.169.254/x", "http://user:hunter2@a.test/x"} {
		c := &Client{Getter: failing{}, Resolver: &seenDNS{}}
		_, err := c.SafeGet(context.Background(), raw)
		if err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v", raw, err)
		}
	}
	u, _ := url.Parse("http://user:hunter2@a.test/x")
	if got := withoutLogin(u); got != "http://***@a.test/x" {
		t.Error(got)
	}
}

type failing struct{}

func (failing) Get(context.Context, string) (*Response, error) { return nil, errors.New("down") }
