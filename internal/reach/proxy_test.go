package reach

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

var proxyTargets = []string{"http://lapi.test:8080/v1", "https://lapi.test/v1", "http://127.0.0.1:8080/", "http://localhost/", "https://a.inner.test/", "http://10.1.2.3/"}

func picks(proxy ProxyFunc) string {
	out := ""
	for _, raw := range proxyTargets {
		u, _ := url.Parse(raw)
		via, err := proxy(&http.Request{URL: u})
		out += fmt.Sprintf("%s %v %v\n", raw, via, err != nil)
	}
	return out
}

func TestPrintTheProxiesOfThisProcess(t *testing.T) {
	if os.Getenv("REACH_PRINT_PROXIES") == "" {
		t.Skip("only as a child of the next test")
	}
	fmt.Print("BEGIN\n" + picks(http.ProxyFromEnvironment) + "END")
}

func TestProxyFromPicksLikeTheStandardLibrary(t *testing.T) {
	used := 0
	for _, env := range []map[string]string{
		{}, {"HTTP_PROXY": "http://p.test:3128"}, {"http_proxy": "p.test:3128"}, {"HTTP_PROXY": "http://upper.test", "http_proxy": "http://lower.test"},
		{"HTTPS_PROXY": "http://upper.test", "https_proxy": "http://lower.test"},
		{"HTTPS_PROXY": "socks5://p.test"}, {"https_proxy": "https://u:p@p.test"}, {"ALL_PROXY": "http://p.test"}, {"HTTP_PROXY": "://broken"},
		{"HTTP_PROXY": "http://p.test", "HTTPS_PROXY": "http://s.test", "NO_PROXY": "inner.test,10.0.0.0/8"}, {"http_proxy": "http://p.test", "no_proxy": "*"},
		{"http_proxy": "http://p.test", "NO_PROXY": "lapi.test:8080", "no_proxy": "other.test"},
	} {
		child := exec.Command(os.Args[0], "-test.run", "^TestPrintTheProxiesOfThisProcess$")
		child.Env = []string{"REACH_PRINT_PROXIES=1"}
		for k, v := range env {
			child.Env = append(child.Env, k+"="+v)
		}
		out, err := child.Output()
		_, rest, ok := strings.Cut(string(out), "BEGIN\n")
		want, _, done := strings.Cut(rest, "END")
		if err != nil || !ok || !done {
			t.Fatalf("%v %s", err, out)
		}
		got := picks(ProxyFrom(func(name string) string { return env[name] }))
		if got != want {
			t.Errorf("%v:\n%swant\n%s", env, got, want)
		}
		used += strings.Count(got, ".test false")
	}
	if used < 10 {
		t.Fatalf("a proxy was picked %d times", used)
	}
}

func TestNewClientUsesTheGivenProxy(t *testing.T) {
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = append(seen, r.Method+" "+r.URL.String()) }))
	defer proxy.Close()
	settings := map[string]string{"http_proxy": proxy.URL, "no_proxy": "direct.invalid"}
	c := NewClient(func(name string) string { return settings[name] })
	if _, err := c.Getter.Get(context.Background(), "http://one.test/get"); err != nil {
		t.Error(err)
	}
	for path, r := range map[string]Request{"plain": {}, "open": {Open: true}, "variant": {Timeout: 3 * time.Second}, "custom": {Connect: 2 * time.Second, Open: true}} {
		seen = nil
		r.Method, r.URL = "GET", "http://one.test/"+path
		if _, err := c.Send(context.Background(), &r); err != nil || len(seen) != 1 || seen[0] != "GET http://one.test/"+path {
			t.Errorf("%s: %v, the proxy saw %v", path, err, seen)
		}
	}
	proxied := &http.Request{URL: &url.URL{Scheme: "http", Host: "direct.invalid"}}
	if u, err := c.Getter.(*HTTPGetter).Proxy(proxied); u != nil || err != nil {
		t.Errorf("no_proxy: %v %v", u, err)
	}
}

func TestAProxyOnABlockedAddressIsReachedOnlyAsTheProxy(t *testing.T) {
	settings := map[string]string{"HTTP_PROXY": "http://[fe80::1]:3128"}
	c := NewClient(func(name string) string { return settings[name] })
	g := c.Getter.(*HTTPGetter)
	dial := g.Client.Transport.(*http.Transport).DialContext
	var refused *BlockedError
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://one.test/", nil)
	if _, err := dial(g.viaProxy(req).Context(), "tcp", "[fe80::1]:3128"); err == nil || errors.As(err, &refused) {
		t.Errorf("the proxy itself: %v", err)
	}
	if _, err := dial(ctx, "tcp", "[fe80::1]:3128"); !errors.As(err, &refused) {
		t.Errorf("the same address without the proxy: %v", err)
	}
}
