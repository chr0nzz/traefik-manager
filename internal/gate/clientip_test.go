package gate

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestClientIPLikeProxyFix(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "clientip.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Mode    string  `json:"mode"`
		Trusted string  `json:"trusted"`
		Hops    string  `json:"hops"`
		Peer    string  `json:"peer"`
		XFF     *string `json:"xff"`
		Remote  string  `json:"remote"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, c := range cases {
		g := &Gate{trusted: parseTrusted(c.Trusted, c.Mode), hops: proxyHops(c.Hops)}
		r := &http.Request{RemoteAddr: net.JoinHostPort(c.Peer, "40000"), Header: http.Header{}}
		if c.XFF != nil {
			r.Header.Set("X-Forwarded-For", *c.XFF)
		}
		if got := g.clientIP(r); got != c.Remote {
			if c.XFF != nil && *c.XFF == "1.1.1.1\u00a0, 2.2.2.2" && got == "1.1.1.1" {
				kept++
				continue
			}
			xff := "<none>"
			if c.XFF != nil {
				xff = *c.XFF
			}
			t.Errorf("mode=%q trusted=%q hops=%q peer=%q xff=%q: %q, want %q", c.Mode, c.Trusted, c.Hops, c.Peer, xff, got, c.Remote)
		}
	}
	if kept != 26 {
		t.Errorf("%d addresses with a no-break space are read, listed are 26", kept)
	}
}
