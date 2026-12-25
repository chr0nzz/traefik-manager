package traefikapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func listen(t *testing.T, network, addr string) *httptest.Server {
	t.Helper()
	l, err := net.Listen(network, addr)
	if err != nil {
		t.Skipf("%s %s: %v", network, addr, err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"name": "r@file"}]`))
	}))
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func TestTraefikAPIOnAnyLocalAddressLikeV1(t *testing.T) {
	v6 := listen(t, "tcp6", "[::1]:0")
	v4 := listen(t, "tcp4", "127.0.0.1:0")
	_, port, _ := net.SplitHostPort(v4.Listener.Addr().String())
	for _, base := range []string{v6.URL, "http://0.0.0.0:" + port, v4.URL} {
		c, logs := client(t, "traefik_api_url: "+base+"\n", nil)
		var complete []bool
		res := c.GetAll(context.Background(), "/api/http/routers", &complete)
		if res.None || len(complete) != 0 {
			t.Errorf("%s: %+v %v %s", base, res, complete, logs.String())
		}
	}
	tls := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`[]`)) }))
	l, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip(err)
	}
	tls.Listener = l
	tls.StartTLS()
	defer tls.Close()
	c, logs := client(t, "traefik_api_url: "+tls.URL+"\n", map[string]string{"TRAEFIK_INSECURE_SKIP_VERIFY": "true"})
	if res := c.GetAll(context.Background(), "/api/http/routers", nil); res.None {
		t.Fatalf("insecure [::1]: %+v %s", res, logs.String())
	}
	if strings.Contains(logs.String(), "not an allowed address") {
		t.Fatal(logs.String())
	}
}
