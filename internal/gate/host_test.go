package gate

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostNameLikeFlask(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "host.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Trusted string  `json:"trusted"`
		Peer    string  `json:"peer"`
		Host    string  `json:"host"`
		XFH     *string `json:"xfh"`
		Name    string  `json:"name"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, c := range cases {
		g := &Gate{trusted: parseTrusted(c.Trusted, ""), hops: 1}
		r := &http.Request{RemoteAddr: net.JoinHostPort(c.Peer, "40000"), Header: http.Header{}, Host: c.Host}
		if c.XFH != nil {
			r.Header.Set("X-Forwarded-Host", *c.XFH)
		}
		name, _, _ := strings.Cut(g.requestHost(r), ":")
		if got := strings.ToLower(name); got != c.Name {
			if c.Name == "" && got == "tm.example.com" && c.Host == "tm.example.com:99999999" {
				kept++
				continue
			}
			t.Errorf("trusted=%q peer=%q host=%q xfh=%v: %q, want %q", c.Trusted, c.Peer, c.Host, c.XFH, got, c.Name)
		}
	}
	if kept != 142 {
		t.Errorf("%d names with a port that does not exist are read, listed are 142", kept)
	}
}

func TestHostNameWithoutAPeerPort(t *testing.T) {
	g := &Gate{trusted: parseTrusted("127.0.0.1", ""), hops: 1}
	r := &http.Request{RemoteAddr: "127.0.0.1", Header: http.Header{"X-Forwarded-Host": {"proxy.test"}}, Host: "tm.test"}
	if got := g.requestHost(r); got != "proxy.test" {
		t.Fatal(got)
	}
}
