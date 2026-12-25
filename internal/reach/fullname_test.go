package reach

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestOnlyWholeNamesGetADot(t *testing.T) {
	full := WithFullName(context.Background())
	for host, want := range map[string]string{"app.test": "app.test.", "app.test.": "app.test.", "traefik": "traefik", "my_app": "my_app", "10.0.0.1": "10.0.0.1", "::1": "::1", "fe80::1%eth0.5": "fe80::1%eth0.5", "": ""} {
		if got := fullName(full, host); got != want {
			t.Errorf("%q: %q", host, got)
		}
		if got := fullName(context.Background(), host); got != host {
			t.Errorf("%q without the wish: %q", host, got)
		}
	}
	for address, want := range map[string]string{"app.test:443": "app.test.:443", "traefik:8080": "traefik:8080", "[::1]:80": "[::1]:80", "odd": "odd"} {
		if got := fullAddress(full, address); got != want {
			t.Errorf("%q: %q", address, got)
		}
	}
}

type wildcardDNS struct {
	mu    sync.Mutex
	asked []string
}

func (d *wildcardDNS) seen() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	asked := d.asked
	d.asked = nil
	return asked
}

func (d *wildcardDNS) serve(t *testing.T) {
	conn, err := net.ListenPacket("udp", "127.0.0.1:53")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			name := q.Name.String()
			d.mu.Lock()
			d.asked = append(d.asked, name)
			d.mu.Unlock()
			m.Response, m.RecursionAvailable, m.Additionals = true, true, nil
			known := strings.HasSuffix(name, ".wild.test.") || name == "traefik." || name == "real.example."
			if !known {
				m.RCode = dnsmessage.RCodeNameError
			} else if q.Type == dnsmessage.TypeA {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 1}, Body: &dnsmessage.AResource{A: [4]byte{127, 0, 0, 1}}}}
			}
			if out, err := m.Pack(); err == nil {
				conn.WriteTo(out, from)
			}
		}
	}()
}

func TestAWildcardOfTheSearchDomainMakesNoRouteUp(t *testing.T) {
	if os.Getenv("TM_TEST_OWN_DNS") == "" {
		conf := filepath.Join(t.TempDir(), "resolv.conf")
		if err := os.WriteFile(conf, []byte("nameserver 127.0.0.1\nsearch wild.test\noptions ndots:0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		script := `ip link set lo up && mount --bind "$1" /etc/resolv.conf || exit 77; exec "$2" -test.run '^TestAWildcardOfTheSearchDomainMakesNoRouteUp$' -test.v`
		cmd := exec.Command("unshare", "-Urmn", "sh", "-c", script, "sh", conf, os.Args[0])
		cmd.Env = append(os.Environ(), "TM_TEST_OWN_DNS=1", "GODEBUG=netdns=go")
		out, err := cmd.CombinedOutput()
		if err != nil && !strings.Contains(string(out), "=== RUN") {
			t.Skipf("no own network here: %v %s", err, out)
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	dns := &wildcardDNS{}
	dns.serve(t)
	var host atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { host.Store(r.Host) }))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p := &Prober{Client: NewClient(noEnv), Clock: MonotonicClock()}
	if !SSRFOK(context.Background(), p.Client.Resolver, "http://gone.example:"+port) {
		t.Fatal("the wildcard does not answer, so this test shows nothing")
	}
	dns.seen()
	for _, alone := range []bool{false, true} {
		p.Alone = alone
		if p.SSRFOK("http://gone.example:" + port) {
			t.Errorf("alone %v: a name that does not exist is an address", alone)
		}
	}
	if out := p.Probe("http://gone.example:"+port, ""); out["ok"] != false {
		t.Errorf("a route that does not exist is up: %v", out)
	}
	for _, name := range dns.seen() {
		if name != "gone.example." {
			t.Errorf("asked for %s", name)
		}
	}
	for _, name := range []string{"traefik", "real.example"} {
		host.Store("")
		target := "http://" + name + ":" + port
		if out := p.Probe(target, ""); !p.SSRFOK(target) || out["ok"] != true || host.Load() != name+":"+port {
			t.Errorf("%s: %v, Host %q", name, out, host.Load())
		}
	}
	if out := p.Probe("http://real.example:1", "http://nas.lan:"+port); out["ok"] != true || out["via_target"] != true {
		t.Errorf("a backend is no longer found through the search domain, as Traefik finds it: %v", out)
	}
	if resp, err := p.Client.Send(context.Background(), &Request{Method: "GET", URL: "http://traefik:" + port}); err != nil || resp.Status != 200 {
		t.Errorf("http://traefik: %v %v", resp, err)
	}
}
