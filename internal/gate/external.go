package gate

import "strings"

func (c *Call) ExternalURL(path string) (string, bool) {
	g := c.q.g
	scheme, ok := g.requestScheme(c.q.r)
	if scheme = strings.ToLower(scheme); !ok && scheme != "http" && scheme != "https" {
		return "", false
	}
	host, ok := plainHost(scheme, strings.ToLower(g.requestHost(c.q.r)))
	if !ok || host == "" {
		return "", false
	}
	return scheme + "://" + host + g.basePath + path, true
}
