package reach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type keyLog struct {
	mu    sync.Mutex
	seen  []string
	conns int
	cfg   *tls.Config
	first int
	srv   *httptest.Server
}

func (k *keyLog) serve(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	k.seen = append(k.seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("X-Api-Key"))
	first := k.first > 0
	if first {
		k.first--
	}
	k.mu.Unlock()
	if first {
		w.WriteHeader(http.StatusMisdirectedRequest)
		return
	}
	if r.URL.Path == "/moved" {
		w.Header().Set("Location", "https://elsewhere.invalid/")
		w.WriteHeader(http.StatusFound)
		return
	}
	fmt.Fprint(w, "ok")
}

func (k *keyLog) offers(version uint16, curves ...tls.CurveID) {
	k.mu.Lock()
	defer k.mu.Unlock()
	c := k.srv.TLS.Clone()
	c.GetConfigForClient, c.MaxVersion, c.CurvePreferences = nil, version, curves
	k.cfg = c
}

func (k *keyLog) took() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := k.seen
	k.seen = nil
	return out
}

func newKeyLog(t *testing.T) (*keyLog, *HTTPGetter) {
	k := &keyLog{}
	k.srv = httptest.NewUnstartedServer(http.HandlerFunc(k.serve))
	k.srv.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.conns++
		return k.cfg, nil
	}}
	k.srv.StartTLS()
	t.Cleanup(k.srv.Close)
	bundle := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.srv.Certificate().Raw}), 0o600)
	env := func(name string) string { return map[string]string{"REQUESTS_CA_BUNDLE": bundle}[name] }
	none := func(*http.Request) (*url.URL, error) { return nil, nil }
	return k, &HTTPGetter{Client: clientVia(env, none, nil), Proxy: none}
}

func keyed(k *keyLog, method, path string, strong bool) *Request {
	return &Request{Method: method, URL: k.srv.URL + path, Header: map[string]string{"X-Api-Key": "secret"}, Open: true, Strong: strong, Body: []byte("{}")}
}

func TestTheKeyNeverReachesAnOlderConnection(t *testing.T) {
	k, g := newKeyLog(t)
	for name, tc := range map[string]struct {
		version uint16
		curves  []tls.CurveID
		strong  bool
	}{
		"post-quantum":  {tls.VersionTLS13, []tls.CurveID{tls.X25519MLKEM768}, true},
		"both":          {tls.VersionTLS13, []tls.CurveID{tls.X25519MLKEM768, tls.X25519}, true},
		"classic":       {tls.VersionTLS13, []tls.CurveID{tls.X25519}, false},
		"only P-256":    {tls.VersionTLS13, []tls.CurveID{tls.CurveP256}, false},
		"only TLS 1.2":  {tls.VersionTLS12, nil, false},
		"another curve": {tls.VersionTLS13, []tls.CurveID{tls.SecP256r1MLKEM768}, true},
	} {
		for _, method := range []string{"GET", "POST", "DELETE"} {
			k.offers(tc.version, tc.curves...)
			g.variants = nil
			resp, err := g.Send(t.Context(), keyed(k, method, "/x", true))
			if seen := k.took(); tc.strong && (err != nil || !resp.Strong() || resp.Curve() == "" || len(seen) != 1) || !tc.strong && (!IsNotStrong(err) || len(seen) != 0) {
				t.Errorf("%s, %s: %v, the server saw %q", name, method, err, seen)
			}
			if resp, err = g.Send(t.Context(), &Request{Method: "GET", URL: k.srv.URL + "/health", Open: true, Fresh: true}); err != nil || resp.Strong() != tc.strong {
				t.Errorf("%s: the health check never refuses and says what it is: %v", name, err)
			}
			if seen := k.took(); len(seen) != 1 || strings.Contains(seen[0], "secret") {
				t.Errorf("%s: %q", name, seen)
			}
		}
	}
}

func TestAConnectionFromBeforeIsNotUsed(t *testing.T) {
	k, g := newKeyLog(t)
	k.offers(tls.VersionTLS13, tls.X25519)
	if _, err := g.Send(t.Context(), keyed(k, "GET", "/a", false)); err != nil {
		t.Fatal(err)
	}
	if k.took(); k.conns != 1 {
		t.Fatalf("%d connections", k.conns)
	}
	if _, err := g.Send(t.Context(), keyed(k, "GET", "/b", true)); !IsNotStrong(err) || len(k.took()) != 0 {
		t.Errorf("the kept classic connection was used: %v", err)
	}
	k.offers(tls.VersionTLS13, tls.X25519MLKEM768)
	g.Send(t.Context(), keyed(k, "GET", "/c", true))
	k.offers(tls.VersionTLS13, tls.X25519)
	resp, err := g.Send(t.Context(), keyed(k, "GET", "/d", true))
	if err != nil || !resp.Strong() {
		t.Errorf("a kept post-quantum connection stays what it is: %v", err)
	}
	if h, err := g.Send(t.Context(), &Request{Method: "GET", URL: k.srv.URL + "/health", Open: true, Fresh: true}); err != nil || h.Strong() {
		t.Errorf("the health check shows what is offered now: %v", err)
	}
	k.took()
	g.clientFor(false, true, false, false, true, Timeout).CloseIdleConnections()
	if _, err := g.Send(t.Context(), keyed(k, "GET", "/e", true)); !IsNotStrong(err) || len(k.took()) != 0 {
		t.Errorf("the next connection is refused: %v", err)
	}
}

func TestTheSecondTryIsCheckedToo(t *testing.T) {
	k, g := newKeyLog(t)
	k.offers(tls.VersionTLS13, tls.X25519MLKEM768)
	g.Send(t.Context(), keyed(k, "GET", "/a", true))
	k.took()
	k.first = 1
	k.offers(tls.VersionTLS13, tls.X25519)
	if _, err := g.Send(t.Context(), keyed(k, "GET", "/b", true)); !IsNotStrong(err) {
		t.Errorf("%v", err)
	}
	if seen := k.took(); !slices.Equal(seen, []string{"GET /b secret"}) {
		t.Errorf("only the post-quantum connection got the key: %q", seen)
	}
	k.offers(tls.VersionTLS13, tls.X25519MLKEM768)
	resp, err := g.Send(t.Context(), keyed(k, "GET", "/moved", true))
	if seen := k.took(); err != nil || resp.Status != 302 || len(seen) != 1 {
		t.Errorf("a redirect is not followed: %v %q", err, seen)
	}
}

func TestWhatCannotBeJudgedIsRefused(t *testing.T) {
	k, g := newKeyLog(t)
	plain := httptest.NewServer(http.HandlerFunc(k.serve))
	defer plain.Close()
	r := keyed(k, "GET", "/x", true)
	r.URL = plain.URL + "/x"
	if _, err := g.Send(t.Context(), r); !IsNotStrong(err) || len(k.took()) != 0 {
		t.Errorf("http: %v", err)
	}
	cfg := g.onlyStrong(&tls.Config{})
	weak, good := tls.ConnectionState{Version: tls.VersionTLS13, CurveID: tls.X25519, ServerName: "proxy.test"}, tls.ConnectionState{Version: tls.VersionTLS13, CurveID: tls.X25519MLKEM768}
	if !IsNotStrong(cfg.VerifyConnection(weak)) || cfg.VerifyConnection(good) != nil || !IsNotStrong(cfg.VerifyConnection(tls.ConnectionState{Version: tls.VersionTLS12, CurveID: tls.X25519MLKEM768})) {
		t.Error("the check itself")
	}
	g.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse("https://Proxy.test:3128") }
	cfg = g.onlyStrong(&tls.Config{})
	if cfg.VerifyConnection(weak) != nil {
		t.Error("the proxy of the environment is not the agent")
	}
	weak.ServerName = "agent.test"
	if !IsNotStrong(cfg.VerifyConnection(weak)) {
		t.Error("behind the proxy the agent is still checked")
	}
	r.URL = "https://proxy.test/x"
	if _, err := g.Send(t.Context(), r); !IsNotStrong(err) {
		t.Errorf("an agent at the address of the proxy cannot be told apart: %v", err)
	}
	var unknown x509.UnknownAuthorityError
	_, err := NewClient(func(string) string { return "" }).Send(context.Background(), keyed(k, "GET", "/x", true))
	if err == nil || IsNotStrong(err) || !strings.Contains(err.Error(), "x509") {
		t.Errorf("a wrong certificate is still a wrong certificate: %v %v", err, unknown)
	}
}
