package reach

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

type names map[string][]string

func (n names) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	list, ok := n[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	var out []netip.Addr
	for _, a := range list {
		out = append(out, netip.MustParseAddr(a))
	}
	return out, nil
}

func TestCheckTarget(t *testing.T) {
	dns := names{"my_app": {"10.0.0.5"}, "App.Example.com": {"203.0.113.5"}, "mixed": {"10.0.0.5", "169.254.169.254"}, "meta": {"169.254.169.254"}, "loop": {"127.0.0.1"}, "empty": {}}
	for raw, want := range map[string]Target{
		"http://my_app:8080": Allowed, "https://App.Example.com/x?q=1": Allowed, "HTTP://my_app": Allowed, "http://u:p@my_app/": Allowed,
		"http://mixed/": Refused, "http://meta/": Refused, "http://x@169.254.169.254/": Refused, "http://my_app@169.254.169.254/": Refused, "http://[fe80::1]/": Refused, "http://0.0.0.0": Refused,
		"http://loop/":       map[bool]Target{true: Refused, false: Allowed}[Blocked(netip.MustParseAddr("127.0.0.1"))],
		"file:///etc/passwd": Refused, "gopher://my_app": Refused, "http://": Refused, "": Refused, "http://a b/": Refused, "http://my_app:x/": Refused,
		"http://nowhere/": Unresolved, "http://empty/": Unresolved,
	} {
		if got := CheckTarget(context.Background(), dns, raw); got != want {
			t.Errorf("%s: %d, want %d", raw, got, want)
		}
	}
}

func TestAProbeWithoutV1KeepsTextsForLater(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad":
			w.WriteHeader(502)
		case "/auth":
			http.Redirect(w, r, "https://login.example.com/", http.StatusFound)
		}
	}))
	defer srv.Close()
	client := &Client{Getter: openGetter{srv.Client()}, Resolver: names{}}
	p := &Prober{Client: client, Clock: MonotonicClock(), Alone: true}
	spec := func(v any) string {
		s, ok := v.(*i18n.Spec)
		if !ok {
			t.Fatalf("%T %v", v, v)
		}
		return i18n.Render(s, i18n.Null)
	}
	if got := p.Probe(srv.URL+"/bad", ""); got["ok"] != false || spec(got["error"]) != "The proxy answered 502, the backend is not reachable" {
		t.Errorf("%v", got)
	}
	if got := p.Probe(srv.URL+"/auth", ""); got["unverified"] != true || !strings.HasPrefix(spec(got["note"]), "The proxy redirected to login.example.com") {
		t.Errorf("%v", got)
	}
	if got := p.ProbeProxy(srv.URL + "/auth"); got["ok"] != true || got["note"] != nil || got["unverified"] != nil {
		t.Errorf("%v", got)
	}
	srv.Close()
	if got := p.Probe(srv.URL, ""); spec(got["error"]) != "connection refused" {
		t.Errorf("%v", got)
	}
}

type openGetter struct{ c *http.Client }

func (g openGetter) Get(context.Context, string) (*Response, error) {
	return nil, errors.New("not used")
}
func (g openGetter) Send(ctx context.Context, r *Request) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.c.Transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return &Response{Status: resp.StatusCode, Location: resp.Header.Get("Location"), Header: resp.Header}, nil
}
