package gate

import (
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

var hostChars = regexp.MustCompile(`(?i)^(?:[a-z0-9.-]+|\[[a-f0-9]*:[a-f0-9.:]+\])(?::[0-9]+)?$`)

func (g *Gate) requestHost(r *http.Request) string {
	host := r.Host
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if g.trusted != nil && g.trusted.contains(peer) {
		if xfh := joinHeader(r.Header, "X-Forwarded-Host"); xfh != "" {
			if parts := i18n.ParseListHeader(xfh); len(parts) >= 1 && parts[len(parts)-1] != "" {
				host = parts[len(parts)-1]
			}
		}
	}
	if !hostChars.MatchString(host) {
		return ""
	}
	return host
}

func (c *Call) HostName() string {
	name, _, _ := strings.Cut(c.q.g.requestHost(c.q.r), ":")
	return strings.ToLower(name)
}
