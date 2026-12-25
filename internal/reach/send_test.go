package reach

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSendInsecureOnlySkipsVerifyWhenAsked(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Basic dTpw" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
	req := &Request{Method: "GET", URL: srv.URL + "/x", Auth: true, User: "u", Pass: "p", Timeout: 2 * time.Second}
	if _, err := g.Send(context.Background(), req); err == nil || !IsCertVerify(err) {
		t.Fatalf("verified request to a self-signed server: %v", err)
	}
	req.Insecure = true
	resp, err := g.Send(context.Background(), req)
	if err != nil || resp.Status != 204 {
		t.Fatalf("insecure request: %v %v", resp, err)
	}
	if v := g.variants[variantKey{insecure: true, timeout: 2 * time.Second}]; v == nil || v.Transport.(*http.Transport).DialContext == nil {
		t.Fatal("insecure client lost the guarded dialer")
	}
	if g.Client.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("verified client changed")
	}
	if _, err := BasicAuth("u", "\u0101"); err == nil {
		t.Fatal("non Latin-1 password accepted")
	}
}

func TestProxyDialSkipsTheCheckOnlyForProxiedRequests(t *testing.T) {
	proxy := "[fe80::1]:3128"
	c := newHTTPClient(func(string) string { return "" }, map[string]bool{proxy: true})
	dial := c.Transport.(*http.Transport).DialContext
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := dial(ctx, "tcp", proxy)
	var blocked *BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("direct dial to the proxy address was not checked: %v", err)
	}
	_, err = dial(context.WithValue(ctx, viaProxyKey{}, "[fe80::2]:3128"), "tcp", proxy)
	if !errors.As(err, &blocked) {
		t.Fatalf("dial tagged for another proxy was not checked: %v", err)
	}
	_, err = dial(context.WithValue(ctx, viaProxyKey{}, proxy), "tcp", proxy)
	if errors.As(err, &blocked) {
		t.Fatalf("proxied dial was checked: %v", err)
	}
}

func TestCredentialErrorHasNoCharacter(t *testing.T) {
	for _, pair := range [][2]string{{"u", "p\u0101"}, {"\U0001f600", "p"}} {
		_, err := BasicAuth(pair[0], pair[1])
		var cred *CredentialError
		if !errors.As(err, &cred) || err.Error() != CredentialText {
			t.Fatalf("%q: %v", pair, err)
		}
		if got := FailureText(err, "https://h.test/", nil); got != CredentialText {
			t.Fatalf("failure text %q", got)
		}
	}
	if h, err := BasicAuth("\u00fcser", "p\u00e4ss"); err != nil || h != "Basic /HNlcjpw5HNz" {
		t.Fatalf("latin-1 credentials: %q %v", h, err)
	}
}

func TestSecretHeadersAreChecked(t *testing.T) {
	for _, name := range []string{"X-Api-Key", "authorization", "X-Gotify-Key", "Access-Token"} {
		if err := CheckSecretHeaders(map[string]string{name: "k\u0101"}); err == nil || err.Error() != CredentialText {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := CheckSecretHeaders(map[string]string{"X-Title": "\u0101", "X-Api-Key": "k\u00e4y"}); err != nil {
		t.Fatalf("checked a header it should not: %v", err)
	}
	if _, err := (&Request{Method: "GET", URL: "https://h.test/", Header: map[string]string{"X-Api-Key": "\u0101"}}).Prepare(); err == nil {
		t.Fatal("Prepare sent a secret header it cannot encode")
	}
}

func TestOpenRequestsSkipTheAddressCheckOnlyWhenAsked(t *testing.T) {
	l, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	srv.Listener = l
	srv.StartTLS()
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(func(string) string { return "" })}
	verified := &Request{Method: "GET", URL: srv.URL + "/x", Timeout: 2 * time.Second, Open: true}
	if _, err := g.Send(context.Background(), verified); err == nil || !IsCertVerify(err) {
		t.Fatalf("open request skipped TLS verification: %v", err)
	}
	for _, insecure := range []bool{true} {
		req := &Request{Method: "GET", URL: srv.URL + "/x", Timeout: 2 * time.Second, Insecure: insecure}
		var blocked *BlockedError
		if _, err := g.Send(context.Background(), req); !errors.As(err, &blocked) {
			t.Fatalf("insecure %v: guarded request reached [::1]: %v", insecure, err)
		}
		req.Open = true
		if resp, err := g.Send(context.Background(), req); err != nil || resp.Status != 204 {
			t.Fatalf("insecure %v: open request: %v %v", insecure, resp, err)
		}
	}
	if g.variants[variantKey{open: true, timeout: 2 * time.Second}].Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify ||
		!g.variants[variantKey{insecure: true, open: true, timeout: 2 * time.Second}].Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify ||
		g.Client.Transport.(*http.Transport).TLSClientConfig.InsecureSkipVerify {
		t.Fatal("TLS verification mixed up between variants")
	}
}

func TestAPasswordWithASlashIsNeverPartOfAnError(t *testing.T) {
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for _, method := range []string{"GET", "POST"} {
		for _, address := range []string{"http://user:LONGpa/ssword@127.0.0.1:1/x", "http://user:/LONGpass@127.0.0.1:1", "http://user:LONG?pass@127.0.0.1:1", "http://user:99999/LONGpass@127.0.0.1:1"} {
			_, err := g.Send(context.Background(), &Request{Method: method, URL: address, Open: true})
			if text := FailureText(err, address, nil); text != CredentialText {
				t.Errorf("%s %s: %v, %s", method, address, err, text)
			}
		}
	}
}
