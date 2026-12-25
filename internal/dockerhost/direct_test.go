package dockerhost

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type maker struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func (m *maker) make(t *testing.T, name string, ca bool) *maker {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: ca, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	by := m
	if by == nil {
		by = &maker{c, key}
	}
	der, err := x509.CreateCertificate(rand.Reader, c, by.cert, &key.PublicKey, by.key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	return &maker{parsed, key}
}

func (m *maker) pem() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: m.cert.Raw})
}

func (m *maker) keyPEM() []byte {
	b, _ := x509.MarshalECPrivateKey(m.key)
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b})
}

type dockerTLS struct {
	dir, address string
	api          *fakeDocker
	srv          *httptest.Server
}

func answersAll() *fakeDocker {
	return &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){"GET /containers/x/json": say(200, "{}"), "POST /containers/x/restart": say(204, "")}}
}

func newDockerTLS(t *testing.T, clientCert bool) *dockerTLS {
	t.Helper()
	d := &dockerTLS{dir: t.TempDir(), api: answersAll()}
	ca := (*maker)(nil).make(t, "CA", true)
	server, client := ca.make(t, "server", false), ca.make(t, "client", false)
	os.WriteFile(filepath.Join(d.dir, "ca.pem"), ca.pem(), 0o600)
	os.WriteFile(filepath.Join(d.dir, "cert.pem"), client.pem(), 0o600)
	os.WriteFile(filepath.Join(d.dir, "key.pem"), client.keyPEM(), 0o600)
	d.srv = httptest.NewUnstartedServer(d.api)
	d.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	d.srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{server.cert.Raw}, PrivateKey: server.key}}}
	if clientCert {
		pool := x509.NewCertPool()
		pool.AddCert(ca.cert)
		d.srv.TLS.ClientAuth, d.srv.TLS.ClientCAs = tls.RequireAndVerifyClientCert, pool
	}
	d.srv.StartTLS()
	t.Cleanup(d.srv.Close)
	d.address = d.srv.Listener.Addr().String()
	return d
}

func listen(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return ln.Addr().String()
}

func plainAnd(onTLS func(net.Conn, *bufio.Reader), posts *atomic.Int32) func(net.Conn) {
	return func(c net.Conn) {
		r := bufio.NewReader(c)
		if first, err := r.Peek(1); err != nil || first[0] == 0x16 {
			onTLS(c, r)
			return
		}
		req, err := http.ReadRequest(r)
		if err != nil {
			return
		}
		if req.Method == "POST" {
			posts.Add(1)
			io.WriteString(c, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
	}
}

func direct(t *testing.T, host string, past *Past, env ...string) *Direct {
	t.Helper()
	vars := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	d, err := OpenDirect(DirectOptions{Host: host, Getenv: from(vars), Past: past})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func both(d *Direct) (int, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	inspect, err := d.Inspect(ctx, "x")
	if err != nil {
		return 0, 0, err
	}
	restart, err := d.Restart(ctx, "x")
	return inspect, restart, err
}

func TestAProxyWithoutTLSStillRestartsTraefikWhenTheVariablesAreSet(t *testing.T) {
	files := newDockerTLS(t, true).dir
	servers := map[string]func(net.Conn, *bufio.Reader){
		"an HTTP answer": func(c net.Conn, _ *bufio.Reader) {
			io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nConnection: close\r\n\r\n")
		},
		"a bare page":      func(c net.Conn, _ *bufio.Reader) { io.WriteString(c, "<html>\r\n<head><title>400 Bad Request</title>") },
		"closed":           func(net.Conn, *bufio.Reader) {},
		"reset":            func(c net.Conn, _ *bufio.Reader) { c.(*net.TCPConn).SetLinger(0) },
		"waits for a line": func(c net.Conn, r *bufio.Reader) { io.Copy(io.Discard, r) },
	}
	for name, onTLS := range servers {
		for vars, env := range map[string][]string{
			"verify and files": {"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=" + files}, "only files": {"DOCKER_CERT_PATH=" + files}, "no such folder": {"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent"},
			"no folder": {"DOCKER_TLS_VERIFY=1"}, "verify is 0": {"DOCKER_TLS_VERIFY=0", "HOME=/nonexistent"},
		} {
			for _, scheme := range []string{"tcp://", ""} {
				t.Run(name+"/"+vars+"/"+scheme, func(t *testing.T) {
					t.Parallel()
					var posts atomic.Int32
					var logs bytes.Buffer
					past := &Past{Path: filepath.Join(t.TempDir(), PastFile), Log: log.New(&logs, "", 0)}
					d := direct(t, scheme+listen(t, plainAnd(onTLS, &posts)), past, env...)
					if inspect, restart, err := both(d); inspect != 200 || restart != 204 || err != nil || posts.Load() != 1 {
						t.Fatalf("%d %d %v, %d restarts", inspect, restart, err, posts.Load())
					}
					if got := logs.String(); strings.Count(got, "answers without TLS") != 1 {
						t.Errorf("log: %q", got)
					}
					if _, err := os.Stat(past.Path); !os.IsNotExist(err) {
						t.Error("a plain address is remembered as TLS")
					}
				})
			}
		}
	}
}

func TestTLSIsNeverGivenUpWhereItWasUsed(t *testing.T) {
	d := newDockerTLS(t, true)
	folder := t.TempDir()
	env := []string{"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=" + d.dir}
	past := func() *Past { return &Past{Path: filepath.Join(folder, PastFile)} }
	if inspect, restart, err := both(direct(t, "tcp://"+d.address, past(), env...)); inspect != 200 || restart != 204 || err != nil {
		t.Fatalf("%d %d %v", inspect, restart, err)
	}
	if info, err := os.Stat(past().Path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	d.srv.Close()
	ln, err := net.Listen("tcp", d.address)
	if err != nil {
		t.Skip("the port is taken")
	}
	plain := answersAll()
	srv := &http.Server{Handler: plain, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.Serve(ln)
	defer srv.Close()
	for name, vars := range map[string][]string{"same variables": env, "files are gone": {"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent"}} {
		again := direct(t, "tcp://"+d.address, past(), vars...)
		_, _, err := both(again)
		if err == nil || len(plain.requests()) != 0 {
			t.Fatalf("%s: went on without TLS: %v", name, plain.requests())
		}
		if text := again.Reason(err); name == "same variables" && !strings.Contains(text, "remove DOCKER_TLS_VERIFY and DOCKER_CERT_PATH") {
			t.Errorf("%s", text)
		}
	}
	if inspect, _, err := both(direct(t, "tcp://"+d.address, past())); inspect != 200 || err != nil {
		t.Errorf("without the variables: %d %v", inspect, err)
	}
}

func TestAServerWithTLSNeverGetsAPlainRequest(t *testing.T) {
	d, other := newDockerTLS(t, true), newDockerTLS(t, true)
	noCert := t.TempDir()
	os.WriteFile(filepath.Join(noCert, "ca.pem"), read(t, filepath.Join(d.dir, "ca.pem")), 0o600)
	mixed := t.TempDir()
	for _, name := range []string{"cert.pem", "key.pem"} {
		os.WriteFile(filepath.Join(mixed, name), read(t, filepath.Join(other.dir, name)), 0o600)
	}
	os.WriteFile(filepath.Join(mixed, "ca.pem"), read(t, filepath.Join(d.dir, "ca.pem")), 0o600)
	for name, dir := range map[string]string{"another CA": other.dir, "no client certificate": noCert, "the certificate of another CA": mixed, "no files": "/nonexistent"} {
		past := &Past{Path: filepath.Join(t.TempDir(), PastFile)}
		_, _, err := both(direct(t, "tcp://"+d.address, past, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+dir))
		if err == nil || len(d.api.requests()) != 0 {
			t.Errorf("%s: %v %v", name, err, d.api.requests())
		}
		_, statErr := os.Stat(past.Path)
		if remembered, spoke := statErr == nil, name == "the certificate of another CA"; remembered != spoke {
			t.Errorf("%s: remembered %v", name, remembered)
		}
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAnHTTPSAddressIsAlwaysChecked(t *testing.T) {
	d := newDockerTLS(t, false)
	own := newDockerTLS(t, false)
	system := filepath.Join(d.dir, "ca.pem")
	for name, c := range map[string]struct {
		env  []string
		want bool
	}{
		"ca.pem":                        {[]string{"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=" + d.dir}, true},
		"only the folder":               {[]string{"DOCKER_CERT_PATH=" + d.dir}, true},
		"only the folder of another CA": {[]string{"DOCKER_CERT_PATH=" + own.dir}, false},
		"no such folder":                {[]string{"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=/nonexistent"}, false},
		"a bundle and another folder":   {[]string{"DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH=" + own.dir, "REQUESTS_CA_BUNDLE=" + system}, true},
		"a bundle and no such folder":   {[]string{"DOCKER_CERT_PATH=/nonexistent", "REQUESTS_CA_BUNDLE=" + system}, true},
		"no variables":                  {nil, false},
	} {
		inspect, restart, err := both(direct(t, "https://"+d.address, nil, c.env...))
		if got := inspect == 200 && restart == 204 && err == nil; got != c.want {
			t.Errorf("%s: %d %d %v", name, inspect, restart, err)
		}
	}
	var posts atomic.Int32
	plain := listen(t, plainAnd(func(c net.Conn, _ *bufio.Reader) { io.WriteString(c, "HTTP/1.1 400 Bad Request\r\n\r\n") }, &posts))
	if _, _, err := both(direct(t, "HTTPS://"+plain, nil, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+d.dir)); err == nil {
		t.Error("https:// was given up")
	}
}

func TestTheVariablesWithAnHTTPProxyThatRefusesTunnels(t *testing.T) {
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.RequestURI)
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer proxy.Close()
	d, err := OpenDirect(DirectOptions{Host: "tcp://docker.test:2375", Getenv: from(map[string]string{"DOCKER_CERT_PATH": newDockerTLS(t, false).dir}),
		Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(proxy.URL) }})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if code, err := d.Inspect(context.Background(), "x"); code != 200 || err != nil || strings.Join(asked, ", ") != "CONNECT docker.test:2375, GET http://docker.test:2375/containers/x/json" {
		t.Fatalf("%d %v %v", code, err, asked)
	}
}

func TestAServerWithBothNeverGetsAPlainRequestWhenItsCertificateIsRefused(t *testing.T) {
	d, other := newDockerTLS(t, false), newDockerTLS(t, false)
	pair := d.srv.TLS.Certificates
	var plain atomic.Int32
	address := listen(t, func(c net.Conn) {
		r := bufio.NewReader(c)
		if first, err := r.Peek(1); err == nil && first[0] != 0x16 {
			plain.Add(1)
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
			return
		}
		tls.Server(peeked{c, r}, &tls.Config{Certificates: pair}).Handshake()
	})
	if _, _, err := both(direct(t, "tcp://"+address, nil, "DOCKER_TLS_VERIFY=1", "DOCKER_CERT_PATH="+other.dir)); err == nil || plain.Load() != 0 {
		t.Errorf("%v, %d plain requests", err, plain.Load())
	}
}

type peeked struct {
	net.Conn
	r *bufio.Reader
}

func (p peeked) Read(b []byte) (int, error) { return p.r.Read(b) }
