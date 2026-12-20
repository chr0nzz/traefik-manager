package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const pinName = "pinned-repo.example.invalid"

func fakeLookup(t *testing.T, answer func(host string) []string) {
	t.Helper()
	prev := lookupIP
	lookupIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if a, err := netip.ParseAddr(host); err == nil {
			return []netip.Addr{a}, nil
		}
		ips := answer(host)
		if ips == nil {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		var out []netip.Addr
		for _, ip := range ips {
			out = append(out, netip.MustParseAddr(ip))
		}
		return out, nil
	}
	t.Cleanup(func() { lookupIP = prev })
}

func TestSSRFOKRefusesWhatTheHostRefuses(t *testing.T) {
	cases := map[string]bool{
		"http://[::1]/repo.git":                false,
		"http://[::ffff:169.254.1.1]/repo.git": false,
		"http://[100::1]/repo.git":             false,
		"http://[64:ff9b::a9fe:1]/repo.git":    false,
		"http://[2001:db8::1]/repo.git":        true,
		"http://[::ffff:10.0.0.1]/repo.git":    true,
	}
	for raw, want := range cases {
		if got := ssrfOK(raw); got != want {
			t.Errorf("%s: got %v want %v", raw, got, want)
		}
	}
}

func TestGitPinNamesTheCheckedAddresses(t *testing.T) {
	fakeLookup(t, func(string) []string { return []string{"203.0.113.5", "2001:db8::5", "203.0.113.5"} })
	pin, ok := gitPin("https://" + pinName + "/r.git")
	want := []string{"-c", "http.curloptResolve=" + pinName + ":443:203.0.113.5,[2001:db8::5]"}
	if !ok || !reflect.DeepEqual(pin, want) {
		t.Fatalf("%v %v", pin, ok)
	}
	pin, ok = gitPin("http://" + pinName + ":8080/r.git")
	if !ok || pin[1] != "http.curloptResolve="+pinName+":8080:203.0.113.5,[2001:db8::5]" {
		t.Fatalf("%v %v", pin, ok)
	}
}

func TestGitPinRefusesBlockedOrMissingAddresses(t *testing.T) {
	for _, ips := range [][]string{{"169.254.169.254"}, {"203.0.113.5", "::1"}, nil} {
		fakeLookup(t, func(string) []string { return ips })
		if _, ok := gitPin("https://" + pinName + "/r.git"); ok {
			t.Errorf("%v allowed", ips)
		}
	}
}

func TestGitPinSkipsTransportsThatDoNotUseCurl(t *testing.T) {
	for _, raw := range []string{"ssh://git@host.example/r.git", "git://host.example/r.git", "http://10.0.0.5/r.git", "http://[2001:db8::1]/r.git"} {
		if pin, ok := gitPin(raw); !ok || pin != nil {
			t.Errorf("%s: %v %v", raw, pin, ok)
		}
	}
}

func TestGitTestRefusesAChangedAnswer(t *testing.T) {
	calls := 0
	fakeLookup(t, func(string) []string {
		calls++
		if calls == 1 {
			return []string{"169.254.169.254"}
		}
		return []string{"203.0.113.5"}
	})
	a := gitTestApp(t, "")
	w := postGitTest(a, map[string]string{"repo_url": "https://" + pinName + "/r.git"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "not allowed") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}

func TestGitConnectsToTheCheckedAddress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	fakeLookup(t, func(string) []string { return []string{"127.0.0.1"} })
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	a := gitTestApp(t, "")
	postGitTest(a, map[string]string{"repo_url": "http://" + pinName + ":" + port + "/r.git"})
	if hits.Load() == 0 {
		t.Fatal("git did not use the checked address")
	}
}
