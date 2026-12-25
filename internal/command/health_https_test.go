package command

import (
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheckOverHTTPS(t *testing.T) {
	for name, c := range map[string]struct {
		auth         tls.ClientAuthType
		status, code int
	}{
		"plain":                {tls.NoClientCert, 302, 0},
		"optional certificate": {tls.RequestClientCert, 200, 0},
		"required certificate": {tls.RequireAnyClientCert, 200, 0},
		"broken":               {tls.NoClientCert, 503, 1},
	} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(c.status) }))
		srv.TLS = &tls.Config{ClientAuth: c.auth}
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.StartTLS()
		for range 20 {
			if got := with(map[string]string{"GUNICORN_BIND": srv.Listener.Addr().String()}, nil, nil, "traefik-manager", "healthcheck"); got.code != c.code {
				t.Errorf("%s: %+v", name, got)
				break
			}
		}
		srv.Close()
	}
}
