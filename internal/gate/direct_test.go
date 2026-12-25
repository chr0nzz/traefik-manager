package gate

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestTheSchemeOfADirectConnection(t *testing.T) {
	g := &Gate{}
	for _, secure := range []bool{false, true} {
		r := httptest.NewRequest("GET", "http://tm.test/", nil)
		want := "http"
		if secure {
			r.TLS, want = &tls.ConnectionState{}, "https"
		}
		r.Header.Set("X-Forwarded-Proto", map[bool]string{true: "http", false: "https"}[secure])
		if got, ok := g.requestScheme(r); got != want || !ok {
			t.Errorf("%s, want %s", got, want)
		}
	}
}
