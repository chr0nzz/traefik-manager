package notify

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type awayFrom struct{ hosts []string }

func (a *awayFrom) RoundTrip(r *http.Request) (*http.Response, error) {
	a.hosts = append(a.hosts, r.URL.Host)
	return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://thief.test/stolen"}},
		Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func TestServicesWithAFixedAddressDoNotFollowRedirects(t *testing.T) {
	for kind, host := range map[string]string{"pushover": "api.pushover.net", "pushbullet": "api.pushbullet.com", "telegram": "api.telegram.org"} {
		web := &awayFrom{}
		s := NewSender()
		s.Client.Transport = web
		ok, text := s.Send(channel("kind", kind, "token", "fixed-host-token-1", "token2", "user-key-12345"), "info", "", "m", "ts")
		if ok || !strings.HasPrefix(text, "HTTP 307") || strings.Contains(text, "fixed-host-token-1") {
			t.Errorf("%s: %v %q", kind, ok, text)
		}
		if len(web.hosts) != 1 || web.hosts[0] != host {
			t.Errorf("%s asked %v", kind, web.hosts)
		}
	}
}
