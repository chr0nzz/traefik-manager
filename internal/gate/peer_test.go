package gate

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTrustedProxiesLikeV1(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "trusted.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Mode    string          `json:"mode"`
		Raw     string          `json:"raw"`
		List    []string        `json:"list"`
		Trusted map[string]bool `json:"trusted"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		tr := parseTrusted(c.Raw, c.Mode)
		if got := tr.list(); !reflect.DeepEqual(got, c.List) {
			t.Errorf("%q %q: list %q, want %q", c.Mode, c.Raw, got, c.List)
		}
		for peer, want := range c.Trusted {
			if got := tr.contains(peer); got != want {
				t.Errorf("%q %q: %q trusted %v, want %v", c.Mode, c.Raw, peer, got, want)
			}
		}
	}
	if got := parseTrusted("10.0.0.0/8,fe80::%eth0/10", "").list(); len(got) != 2 || got[0] != "10.0.0.0/8" {
		t.Errorf("listed as %q", got)
	}
	if !parseTrusted("fe80::1%eth0", "").contains("fe80::1%eth1") {
		t.Error("a network with a zone no longer matches")
	}
}

func TestReplyHeaders(t *testing.T) {
	write := func(r Reply) *http.Response {
		q := &request{g: &Gate{}, r: httptest.NewRequest("GET", "/api/x", nil), pathInfo: "/api/x"}
		w := httptest.NewRecorder()
		q.writeQuiet(w, replyResponse(r))
		return w.Result()
	}
	res := write(Reply{Status: 200, Ctype: "image/png", Body: []byte("abc"),
		Header: http.Header{"Cache-Control": {"public, max-age=5"}, "Etag": {`"x"`}, "X-Frame-Options": {"ALLOWALL"}}})
	if res.Header.Get("Cache-Control") != "public, max-age=5" || res.Header.Get("Pragma") != "" || res.Header.Get("Expires") != "" ||
		res.Header.Get("Etag") != `"x"` || res.Header.Get("Content-Length") != "3" {
		t.Errorf("headers %v", res.Header)
	}
	if res.Header.Get("X-Frame-Options") != "DENY" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("security headers %v", res.Header)
	}
	res = write(Reply{Status: 416, Ctype: "text/html", Header: http.Header{"Content-Range": {"bytes */3"}}})
	if res.Header.Get("Cache-Control") != "no-store, no-cache, must-revalidate" || res.Header.Get("Content-Range") != "bytes */3" {
		t.Errorf("headers without a cache rule %v", res.Header)
	}
	res = write(Reply{Status: 304, Header: http.Header{"Cache-Control": {"no-cache"}}})
	if _, has := res.Header["Content-Type"]; has || res.Header.Get("Content-Length") != "" {
		t.Errorf("304 headers %v", res.Header)
	}
}
