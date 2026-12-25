package reach

import (
	"context"
	"net"
	"net/netip"
	"strings"
)

type fullNameKey struct{}

func WithFullName(ctx context.Context) context.Context {
	return context.WithValue(ctx, fullNameKey{}, true)
}

func fullName(ctx context.Context, host string) string {
	if full, _ := ctx.Value(fullNameKey{}).(bool); !full || !strings.Contains(host, ".") || strings.HasSuffix(host, ".") {
		return host
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return host
	}
	return host + "."
}

func fullAddress(ctx context.Context, address string) string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	return net.JoinHostPort(fullName(ctx, host), port)
}

type systemNames struct{ *net.Resolver }

func (s systemNames) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return s.Resolver.LookupNetIP(ctx, network, fullName(ctx, host))
}
