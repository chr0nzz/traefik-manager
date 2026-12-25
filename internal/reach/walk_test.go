package reach

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []netip.Addr
	for _, ip := range ips {
		out = append(out, netip.MustParseAddr(ip))
	}
	return out, nil
}

type scripted struct {
	script map[string][2]any
	seen   []string
}

func (s *scripted) Get(ctx context.Context, target string) (*Response, error) {
	s.seen = append(s.seen, target)
	for k, v := range s.script {
		if requestURL(k) == target {
			loc, _ := v[1].(string)
			return &Response{Status: int(v[0].(float64)), Location: loc, URL: target}, nil
		}
	}
	return &Response{Status: 200, URL: target}, nil
}

type walkFile struct {
	DNS   fakeDNS  `json:"dns"`
	SSRF  [][3]any `json:"ssrf"`
	Joins [][4]any `json:"joins"`
	Walks []struct {
		Start   string            `json:"start"`
		Script  map[string][2]any `json:"script"`
		Targets []string          `json:"targets"`
		Status  int               `json:"status"`
		Blocked string            `json:"blocked"`
	} `json:"walks"`
}

func loadWalk(t *testing.T) walkFile {
	raw, err := os.ReadFile(filepath.Join("testdata", "walk.json"))
	if err != nil {
		t.Fatal(err)
	}
	var w walkFile
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	return w
}

var portNobodyListensOn = map[string]bool{"http://idp.example.test:0": true, "http://idp.example.test:99999": true, "ftp://idp.example.test": true}

func TestSSRFOKLikeV1(t *testing.T) {
	w := loadWalk(t)
	for _, c := range w.SSRF {
		u, want, odd := c[0].(string), c[1].(bool), c[2].(bool)
		got := SSRFOK(context.Background(), w.DNS, u)
		if refused := portNobodyListensOn[u]; got != want && !(odd && refused) {
			t.Errorf("%s: %v, want %v", u, got, want)
		} else if refused && got {
			t.Errorf("%s: allowed", u)
		}
	}
}

func TestJoinLikeURLJoin(t *testing.T) {
	w := loadWalk(t)
	for _, c := range w.Joins {
		base, loc, want, odd := c[0].(string), c[1].(string), c[2].(string), c[3].(bool)
		got, ok := Join(base, loc)
		if odd {
			if ok && got != want {
				t.Errorf("urljoin(%q, %q): %q, Python %q", base, loc, got, want)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("urljoin(%q, %q): %q %v, want %q", base, loc, got, ok, want)
		}
	}
}

func TestSafeGetLikeV1(t *testing.T) {
	w := loadWalk(t)
	for _, c := range w.Walks {
		g := &scripted{script: c.Script}
		cl := &Client{Getter: g, Resolver: w.DNS}
		resp, err := cl.SafeGet(context.Background(), c.Start)
		var want []string
		for _, tg := range c.Targets {
			want = append(want, requestURL(tg))
		}
		if !reflect.DeepEqual(g.seen, want) {
			t.Errorf("%s: fetched %q, want %q", c.Start, g.seen, want)
		}
		if c.Blocked != "" {
			var b *BlockedError
			if !errors.As(err, &b) || b.Error() != c.Blocked {
				t.Errorf("%s: %v, want blocked %q", c.Start, err, c.Blocked)
			}
			continue
		}
		if err != nil || resp.Status != c.Status {
			t.Errorf("%s: %v %v, want %d", c.Start, resp, err, c.Status)
		}
	}
}
