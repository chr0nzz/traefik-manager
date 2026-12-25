package staticedit

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"go.yaml.in/yaml/v3"
)

const cloudflareCaptured = "2026-07-23"

var (
	cloudflare = []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
		"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
		"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
		"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	}
	privateRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"}
)

type Preview struct {
	EntryPoint string
	Cloudflare bool
	Private    bool
	Custom     any
}

func rangeKey(s string) string {
	if p, ok := network(s); ok {
		return p.String()
	}
	return strings.ToLower(settings.PyStrip(s))
}

func mergeRanges(existing, additions []string) (final, added []string) {
	seen := map[string]bool{}
	for _, c := range existing {
		seen[rangeKey(c)] = true
	}
	added = []string{}
	for _, c := range additions {
		if k := rangeKey(c); !seen[k] {
			seen[k] = true
			added = append(added, c)
		}
	}
	return append(append([]string{}, existing...), added...), added
}

func sequence(m *yaml.Node, key string) *yaml.Node {
	if n := get(m, key); n != nil && n.Kind == yaml.SequenceNode {
		return n
	}
	return nil
}

func texts(seq *yaml.Node) []string {
	out := []string{}
	if seq != nil {
		for _, c := range seq.Content {
			out = append(out, pyText(value(follow(c))))
		}
	}
	return out
}

func TrustedIPs(budget *routes.Budget, src string, in Preview) (map[string]any, error) {
	return twice(budget, src, func(open func() *editor) map[string]any { return open().trustedIPs(in) })
}

func (e *editor) trustedIPs(in Preview) map[string]any {
	eps := dict(e.root, entryPointsKey(e.root))
	summary := []any{}
	if eps != nil {
		for i := 0; i+1 < len(eps.Content); i += 2 {
			address, current := "", []string{}
			if ep := follow(eps.Content[i+1]); ep.Kind == yaml.MappingNode {
				if v, ok := scalarOf(ep, "address"); ok {
					address = pyText(v)
				}
				if fh := dict(ep, "forwardedHeaders"); fh != nil {
					current = texts(sequence(fh, "trustedIPs"))
				}
			}
			summary = append(summary, map[string]any{"name": eps.Content[i].Value, "address": address, "trusted_ips": strs(current)})
		}
	}
	body := map[string]any{"ok": true, "entrypoints": summary, "cloudflare_captured": cloudflareCaptured,
		"cloudflare_ranges": strs(cloudflare), "private_ranges": strs(privateRanges)}
	if in.EntryPoint == "" {
		return body
	}
	if eps == nil || !has(eps, in.EntryPoint) {
		refuse(400, `Entrypoint "%(entrypoint)s" not found in static config`, param("entrypoint", in.EntryPoint))
	}
	custom := cidrList(in.Custom)
	invalid := badCIDRs(custom)
	var additions []string
	if in.Cloudflare {
		additions = append(additions, cloudflare...)
	}
	if in.Private {
		additions = append(additions, privateRanges...)
	}
	for _, c := range custom {
		if _, ok := network(c); ok {
			additions = append(additions, c)
		}
	}
	ep := dictOrNew(eps, in.EntryPoint)
	fh := dictOrNew(ep, "forwardedHeaders")
	list := sequence(fh, "trustedIPs")
	existing := texts(list)
	final, added := mergeRanges(existing, additions)
	if list != nil {
		for _, c := range added {
			if e.doc.Append(list, doubleQuoted(c)) != nil {
				stop()
			}
		}
	} else {
		nodes := make([]any, len(final))
		for i, c := range final {
			nodes[i] = doubleQuoted(c)
		}
		e.set(fh, "trustedIPs", nodes)
	}
	e.set(ep, "forwardedHeaders", fh)
	e.set(eps, in.EntryPoint, ep)
	raw, parsed := e.finish()
	for k, v := range map[string]any{"entrypoint": in.EntryPoint, "existing": strs(existing), "added": strs(added), "final": strs(final),
		"invalid": strs(invalid), "raw": raw, "parsed": parsed} {
		body[k] = v
	}
	return body
}
