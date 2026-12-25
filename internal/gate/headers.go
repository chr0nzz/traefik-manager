package gate

import (
	"net/http"
	"strings"
)

const (
	PolicyHeader  = "Content-Security-Policy"
	ContentPolicy = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: http: https:; font-src 'self' data:; connect-src 'self'; " +
		"worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
)

func ShownAsPage(h http.Header) bool {
	kind, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "text/html", "text/plain", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		return true
	}
	return false
}

func SetPolicy(h http.Header) {
	if ShownAsPage(h) {
		h.Set(PolicyHeader, ContentPolicy)
	}
}
