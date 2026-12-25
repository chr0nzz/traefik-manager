package gitbackup

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
)

type brokenDNS struct{ err net.DNSError }

func (b brokenDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	b.err.Name = host
	return nil, &b.err
}

func TestOnlyAMissingNameMayGoThroughTheProxy(t *testing.T) {
	r := &Runner{BackupDir: t.TempDir(), Environ: testEnv(t, map[string]string{"https_proxy": "http://proxy.example.test:3128"}), Author: Host}
	address := "https://missing.example.test/r.git"
	r.Resolver = brokenDNS{net.DNSError{Err: "no such host", IsNotFound: true}}
	if rt, ok := r.route(context.Background(), address, nil); !ok || !strings.Contains(strings.Join(rt.env, "\n"), "proxy.example.test") {
		t.Errorf("a missing name does not use the proxy: %v %v", rt, ok)
	}
	for _, err := range []net.DNSError{{Err: "server misbehaving", IsTemporary: true}, {Err: "i/o timeout", IsTimeout: true}, {Err: "refused"}} {
		r.Resolver = brokenDNS{err}
		if rt, ok := r.route(context.Background(), address, nil); ok {
			t.Errorf("%s: %v", err.Err, rt)
		}
	}
}
