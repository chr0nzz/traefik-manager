package reach

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	file string
}

func newCA(t *testing.T, dir, name string) *testCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	file := filepath.Join(dir, name+".crt")
	os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	return &testCA{cert: cert, key: key, file: file}
}

func (ca *testCA) issue(t *testing.T, dir, name string) (string, string, tls.Certificate) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	certFile, keyFile := filepath.Join(dir, name+".pem"), filepath.Join(dir, name+".key")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
	os.WriteFile(certFile, certPEM, 0o600)
	os.WriteFile(keyFile, keyPEM, 0o600)
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile, pair
}

func tlsServer(t *testing.T, pair tls.Certificate, clients *x509.CertPool, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	if clients != nil {
		srv.TLS.ClientAuth, srv.TLS.ClientCAs = tls.RequireAndVerifyClientCert, clients
	}
	srv.Config.ErrorLog = nil
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestClientCertificateAndCA(t *testing.T) {
	dir := t.TempDir()
	ca, other := newCA(t, dir, "ca"), newCA(t, dir, "other")
	_, _, server := ca.issue(t, dir, "server")
	cert, key, _ := ca.issue(t, dir, "client")
	badCert, badKey, _ := other.issue(t, dir, "stranger")
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	var seen string
	srv := tlsServer(t, server, pool, func(w http.ResponseWriter, r *http.Request) { seen = r.TLS.PeerCertificates[0].Subject.CommonName })
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	send := func(f TLSFiles) error {
		_, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, Open: true, Files: f})
		return err
	}
	if err := send(TLSFiles{Cert: cert, Key: key, CA: ca.file}); err != nil || seen != "client" {
		t.Fatalf("%v, server saw %q", err, seen)
	}
	folder := filepath.Join(dir, "cas[1]")
	os.Mkdir(folder, 0o755)
	os.Rename(ca.file, filepath.Join(folder, "ca.crt"))
	if err := send(TLSFiles{Cert: cert, Key: key, CA: folder}); err != nil {
		t.Errorf("CA folder: %v", err)
	}
	ca.file = filepath.Join(folder, "ca.crt")
	for name, f := range map[string]TLSFiles{
		"no certificate": {CA: ca.file}, "wrong CA": {Cert: cert, Key: key, CA: other.file}, "stranger": {Cert: badCert, Key: badKey, CA: ca.file},
		"no CA": {Cert: cert, Key: key}, "key of another": {Cert: cert, Key: badKey, CA: ca.file}, "missing key": {Cert: cert, Key: key + "x", CA: ca.file},
		"missing CA": {Cert: cert, Key: key, CA: "/nope"}, "CA without certificates": {Cert: cert, Key: key, CA: key},
	} {
		seen = ""
		if err := send(f); err == nil || seen != "" {
			t.Errorf("%s: answered (%v)", name, err)
		} else if strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("%s: %v", name, err)
		}
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	if _, err := g.Send(context.Background(), &Request{Method: "GET", URL: plain.URL, Open: true, Files: TLSFiles{Cert: "/nope", CA: "/nope"}}); err != nil {
		t.Errorf("plain http reads the certificate files: %v", err)
	}
}

func TestReplacedCertificateIsUsed(t *testing.T) {
	dir := t.TempDir()
	ca := newCA(t, dir, "ca")
	_, _, server := ca.issue(t, dir, "server")
	cert, key, _ := ca.issue(t, dir, "client")
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	var seen string
	srv := tlsServer(t, server, pool, func(w http.ResponseWriter, r *http.Request) { seen = r.TLS.PeerCertificates[0].Subject.CommonName })
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	req := &Request{Method: "GET", URL: srv.URL, Open: true, Files: TLSFiles{Cert: cert, Key: key, CA: ca.file}}
	if _, err := g.Send(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	c2, k2, _ := ca.issue(t, dir, "renewed")
	os.Rename(c2, cert)
	os.Rename(k2, key)
	if _, err := g.Send(context.Background(), req); err != nil || seen != "renewed" {
		t.Fatalf("%v, server saw %q", err, seen)
	}
	if len(g.customs) != 2 {
		t.Errorf("%d clients", len(g.customs))
	}
}

func TestCustomTimeoutsAndClientCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for _, d := range []time.Duration{time.Millisecond, 1500 * time.Millisecond, 121 * time.Second} {
		for _, r := range []*Request{{Connect: d}, {Connect: 5 * time.Second, Timeout: d}} {
			r.Method, r.URL, r.Open = "GET", srv.URL, true
			if _, err := g.Send(context.Background(), r); !errors.Is(err, ErrTimeout) {
				t.Errorf("connect %s read %s: %v", r.Connect, r.Timeout, err)
			}
		}
	}
	for i := 1; i <= 20; i++ {
		r := &Request{Method: "GET", URL: srv.URL, Open: true, Connect: time.Duration(i) * time.Second, Timeout: 25 * time.Second}
		if _, err := g.Send(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	if len(g.customs) != maxCustomClients || len(g.variants) != 0 {
		t.Errorf("%d custom clients, %d others", len(g.customs), len(g.variants))
	}
	r := &Request{Timeout: 20 * time.Second, Connect: 5 * time.Second}
	if c, d, total := r.limits(); c != 5*time.Second || d != 20*time.Second || total != 85*time.Second {
		t.Errorf("limits %s %s %s", c, d, total)
	}
	if _, _, total := (&Request{Timeout: 5 * time.Second}).limits(); total != 10*time.Second {
		t.Errorf("plain total %s", total)
	}
}

func TestReadTimeoutBetweenBytes(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			for range 6 {
				w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(400 * time.Millisecond)
			}
		case "/stuck":
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			<-stop
		case "/silent":
			<-stop
		}
	}))
	defer srv.Close()
	defer close(stop)
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	send := func(path string) (*Response, error) {
		return g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL + path, Open: true, Connect: time.Second, Timeout: time.Second})
	}
	if r, err := send("/slow"); err != nil || string(r.Body) != "xxxxxx" {
		t.Errorf("slow body: %v", err)
	}
	for _, path := range []string{"/stuck", "/silent"} {
		start := time.Now()
		if _, err := send(path); Kind(err) != "read_timeout" || time.Since(start) > 4*time.Second {
			t.Errorf("%s: %v (%s) after %s", path, err, Kind(err), time.Since(start))
		}
	}
}

func TestBodyCapPerRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, MaxBody+1)) }))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for limit, ok := range map[int64]bool{0: false, 10: false, MaxBody: false, MaxBody + 1: true} {
		r, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, MaxBody: limit})
		if (err == nil) != ok || (!ok && !errors.Is(err, ErrTooLarge)) || (ok && len(r.Body) != MaxBody+1) {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestCustomRequestsAreNeverSentTwice(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) > 1 {
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}
	}))
	defer srv.Close()
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	for i, want := range []string{"", "closed"} {
		_, err := g.Send(context.Background(), &Request{Method: "GET", URL: srv.URL, Open: true, Connect: 2 * time.Second})
		if (err == nil) != (want == "") || (err != nil && Kind(err) != want) {
			t.Errorf("request %d: %v", i, err)
		}
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("%d requests arrived for 2", n)
	}
}

func TestSecretHeadersAreLatin1(t *testing.T) {
	r, err := (&Request{Method: "GET", URL: "http://x.test", Header: map[string]string{"X-Api-Key": "k\u00fc", "X-Title": "t\u00fc"}}).Prepare()
	if err != nil || r.Header.Get("X-Api-Key") != "k\xfc" || r.Header.Get("X-Title") != "t\u00fc" {
		t.Errorf("%v %q", err, r.Header)
	}
}

func TestStream(t *testing.T) {
	dir := t.TempDir()
	ca := newCA(t, dir, "ca")
	_, _, server := ca.issue(t, dir, "server")
	plainHits := 0
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { plainHits++; w.Write([]byte("plain")) }))
	defer plain.Close()
	var srv *httptest.Server
	srv = tlsServer(t, server, nil, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write(bytes.Repeat([]byte("x"), MaxBody+5))
		case "/moved":
			http.Redirect(w, r, "/big", http.StatusFound)
		case "/downgrade":
			http.Redirect(w, r, plain.URL, http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/meta":
			http.Redirect(w, r, "https://169.254.169.254/x", http.StatusFound)
		default:
			w.WriteHeader(404)
		}
	})
	g := &HTTPGetter{Client: NewHTTPClient(noEnv)}
	get := func(target string, change func(*Request)) (int, int64, error) {
		r := &Request{Method: "GET", URL: target, Connect: 5 * time.Second, Files: TLSFiles{CA: ca.file}}
		if change != nil {
			change(r)
		}
		status, n := 0, int64(0)
		err := (&Client{Getter: g}).Stream(context.Background(), r, func(resp *Response, body io.Reader) error {
			status = resp.Status
			var err error
			n, err = io.Copy(io.Discard, body)
			return err
		})
		return status, n, err
	}
	for _, path := range []string{"/big", "/moved"} {
		if status, n, err := get(srv.URL+path, nil); status != 200 || n != MaxBody+5 || err != nil {
			t.Errorf("%s: %d %d %v", path, status, n, err)
		}
	}
	if status, _, err := get(srv.URL+"/none", nil); status != 404 || err != nil {
		t.Errorf("404: %d %v", status, err)
	}
	for _, target := range []string{srv.URL + "/downgrade", srv.URL + "/loop", srv.URL + "/meta", plain.URL} {
		if status, _, err := get(target, nil); status != 0 || Kind(err) != "blocked" {
			t.Errorf("%s: %d %v", target, status, err)
		}
	}
	if plainHits != 0 {
		t.Errorf("%d requests without TLS", plainHits)
	}
	if _, _, err := get(srv.URL+"/big", func(r *Request) { r.Auth = true }); err == nil {
		t.Error("sent credentials")
	}
	if _, _, err := get(srv.URL+"/big", func(r *Request) { r.Header = map[string]string{"X-Api-Key": "k"} }); err == nil {
		t.Error("sent a key")
	}
}
