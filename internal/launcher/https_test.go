package launcher

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/startup"
)

type issued struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

var serial = int64(100)

func issue(t *testing.T, name string, by *issued, ca bool) *issued {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial++
	want := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: ca, BasicConstraintsValid: true, DNSNames: []string{name}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	if ca {
		want.KeyUsage = x509.KeyUsageCertSign
	} else {
		want.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
	}
	from := &issued{want, key}
	if by != nil {
		from = by
	}
	raw, err := x509.CreateCertificate(rand.Reader, want, from.cert, &key.PublicKey, from.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(raw)
	return &issued{cert, key}
}

func (i *issued) pem() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.cert.Raw})
}

func (i *issued) keyPEM() []byte {
	raw, _ := x509.MarshalPKCS8PrivateKey(i.key)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
}

func (i *issued) pair() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{i.cert.Raw}, PrivateKey: i.key}
}

func put(t *testing.T, path string, parts ...[]byte) string {
	t.Helper()
	tmp := path + ".new"
	if err := os.WriteFile(tmp, bytes.Join(parts, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	return path
}

func startHTTPS(t *testing.T, files TLSFiles) (string, *safeBuffer) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
	t.Setenv("CONFIG_PATHS", filepath.Join(dir, "dynamic.yml"))
	t.Setenv("BACKUP_DIR", filepath.Join(dir, "backups"))
	os.WriteFile(filepath.Join(dir, "manager.yml"), []byte("setup_complete: true\npassword_hash: x\n"), 0o600)
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	here, _ := os.Getwd()
	t.Chdir(here)
	c := &Config{Role: RoleHost, Network: "tcp", Address: freeAddr(t), AppDir: root, GracefulAfter: 5 * time.Second, TLS: files}
	var logs safeBuffer
	code := make(chan int, 1)
	go func() { code <- Run(c, log.New(&logs, "", 0)) }()
	for end := time.Now().Add(10 * time.Second); !strings.Contains(logs.String(), startup.UpAndReady) && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if !strings.Contains(logs.String(), "Serving HTTPS with "+files.Cert) {
		t.Fatalf("not started\n%s", logs.String())
	}
	t.Cleanup(func() {
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		if got := <-code; got != 0 {
			t.Errorf("exit code %d", got)
		}
	})
	return c.Address, &logs
}

func dial(addr string, cfg *tls.Config) (tls.ConnectionState, string, error) {
	conn, err := tls.Dial("tcp", addr, cfg)
	if err != nil {
		return tls.ConnectionState{}, "", err
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET /login HTTP/1.1\r\nHost: tm.test\r\nConnection: close\r\n\r\n")
	raw, err := io.ReadAll(conn)
	line, _, _ := strings.Cut(string(raw), "\r\n")
	if line == "" && err == nil {
		err = io.ErrUnexpectedEOF
	}
	return conn.ConnectionState(), line, err
}

func TestHTTPSFromTheStartCommand(t *testing.T) {
	dir := t.TempDir()
	root := issue(t, "root", nil, true)
	middle := issue(t, "middle", root, true)
	first, second := issue(t, "tm.test", middle, false), issue(t, "tm.test", middle, false)
	files := TLSFiles{Cert: put(t, filepath.Join(dir, "c.pem"), first.pem(), middle.pem()), Key: put(t, filepath.Join(dir, "k.pem"), first.keyPEM())}
	addr, logs := startHTTPS(t, files)
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	trusting := &tls.Config{RootCAs: pool, ServerName: "tm.test", NextProtos: []string{"h2", "http/1.1"}}
	served := func() *big.Int {
		t.Helper()
		state, line, err := dial(addr, trusting)
		if err != nil || line != "HTTP/1.1 200 OK" || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "http/1.1" {
			t.Fatalf("%v %q %+v", err, line, state)
		}
		return state.PeerCertificates[0].SerialNumber
	}
	if served().Cmp(first.cert.SerialNumber) != 0 {
		t.Error("another certificate")
	}
	if _, _, err := dial(addr, &tls.Config{RootCAs: pool, ServerName: "tm.test", MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}); err == nil {
		t.Error("TLS 1.1 is accepted")
	}
	if state, _, err := dial(addr, &tls.Config{RootCAs: pool, ServerName: "tm.test", MaxVersion: tls.VersionTLS12}); err != nil || state.Version != tls.VersionTLS12 {
		t.Errorf("TLS 1.2: %v", err)
	}
	resp, err := http.Get("http://" + addr + "/login")
	if err != nil {
		t.Fatal(err)
	}
	text, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 || strings.Contains(string(text), "<html") {
		t.Errorf("plain HTTP answers %d %s", resp.StatusCode, text)
	}
	if strings.Contains(logs.String(), "handshake error") && strings.Contains(logs.String(), "client sent an HTTP request") {
		t.Errorf("a health check fills the log\n%s", logs.String())
	}
	put(t, files.Cert, second.pem(), middle.pem())
	if served().Cmp(first.cert.SerialNumber) != 0 || !strings.Contains(logs.String(), "changed HTTPS files are not used") {
		t.Errorf("a half renewed pair is used\n%s", logs.String())
	}
	served()
	if n := strings.Count(logs.String(), "changed HTTPS files are not used"); n != 1 {
		t.Errorf("told %d times", n)
	}
	put(t, files.Key, second.keyPEM())
	if served().Cmp(second.cert.SerialNumber) != 0 || !strings.Contains(logs.String(), "Read the changed HTTPS files again") {
		t.Errorf("the renewed certificate is not used\n%s", logs.String())
	}
	os.Remove(files.Key)
	if served().Cmp(second.cert.SerialNumber) != 0 {
		t.Error("a missing key file changes the certificate")
	}
	if strings.Contains(logs.String(), "PRIVATE") {
		t.Error("the key is in the log")
	}
}

func TestClientCertificatesAreAskedFor(t *testing.T) {
	dir := t.TempDir()
	root, foreign := issue(t, "root", nil, true), issue(t, "foreign", nil, true)
	middle := issue(t, "middle", root, true)
	server, friend, stranger := issue(t, "tm.test", middle, false), issue(t, "friend", root, false), issue(t, "stranger", foreign, false)
	one := put(t, filepath.Join(dir, "all.pem"), server.pem(), server.keyPEM())
	authorities := put(t, filepath.Join(dir, "ca.pem"), root.pem(), middle.pem())
	pool := x509.NewCertPool()
	pool.AddCert(root.cert)
	for _, c := range []struct {
		auth                      tls.ClientAuthType
		nobody, friend, strangers bool
	}{{tls.NoClientCert, true, true, true}, {tls.VerifyClientCertIfGiven, true, true, false}, {tls.RequireAndVerifyClientCert, false, true, false}} {
		t.Run(fmt.Sprint(c.auth), func(t *testing.T) {
			addr, _ := startHTTPS(t, TLSFiles{Cert: one, ClientCAs: authorities, ClientAuth: c.auth})
			for name, want := range map[string]struct {
				ok   bool
				cert []tls.Certificate
			}{"nobody": {c.nobody, nil}, "friend": {c.friend, []tls.Certificate{friend.pair()}}, "stranger": {c.strangers, []tls.Certificate{stranger.pair()}}} {
				cfg := &tls.Config{RootCAs: pool, ServerName: "tm.test"}
				if want.cert != nil {
					cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &want.cert[0], nil }
				}
				_, line, err := dial(addr, cfg)
				if (err == nil && line == "HTTP/1.1 200 OK") != want.ok {
					t.Errorf("%s: %q %v", name, line, err)
				}
			}
		})
	}
}

func TestBadHTTPSFilesStopTheStart(t *testing.T) {
	dir := t.TempDir()
	a, b := issue(t, "a", nil, false), issue(t, "b", nil, false)
	cert, key := put(t, filepath.Join(dir, "a.pem"), a.pem()), put(t, filepath.Join(dir, "a.key"), a.keyPEM())
	other, empty := put(t, filepath.Join(dir, "b.key"), b.keyPEM()), put(t, filepath.Join(dir, "empty"))
	t.Setenv("SETTINGS_PATH", filepath.Join(dir, "manager.yml"))
	here, _ := os.Getwd()
	t.Chdir(here)
	for name, c := range map[string]struct {
		files TLSFiles
		want  string
	}{
		"no certificate": {TLSFiles{Cert: filepath.Join(dir, "no.pem"), Key: key}, "cannot read the certificate"},
		"no key":         {TLSFiles{Cert: cert, Key: filepath.Join(dir, "no.key")}, "cannot read the key"},
		"no key given":   {TLSFiles{Cert: cert}, "cannot use the certificate"},
		"another key":    {TLSFiles{Cert: cert, Key: other}, "cannot use the certificate"},
		"empty":          {TLSFiles{Cert: empty, Key: key}, "cannot use the certificate"},
		"a folder":       {TLSFiles{Cert: dir, Key: key}, "cannot read the certificate"},
		"no authority":   {TLSFiles{Cert: cert, Key: key, ClientCAs: empty, ClientAuth: tls.RequireAndVerifyClientCert}, "no certificate in"},
	} {
		var logs safeBuffer
		conf := &Config{Role: RoleHost, Network: "tcp", Address: freeAddr(t), AppDir: dir, GracefulAfter: time.Second, TLS: c.files}
		if code := Run(conf, log.New(&logs, "", 0)); code != 1 || !strings.Contains(logs.String(), c.want) || strings.Contains(logs.String(), "PRIVATE") {
			t.Errorf("%s: %d %s", name, code, logs.String())
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".secret_key")); len(left) != 0 {
		t.Error("a refused start wrote files")
	}
}

func TestOnlyTheOwnHealthCheckIsKeptOutOfTheLog(t *testing.T) {
	var out bytes.Buffer
	l := log.New(withoutHealthChecks{&out}, "", 0)
	for _, c := range []struct {
		line string
		kept bool
	}{
		{"http: TLS handshake error from 127.0.0.1:1: client sent an HTTP request to an HTTPS server", false},
		{"http: TLS handshake error from [::1]:1: tls: client didn't provide a certificate", false},
		{"http: TLS handshake error from 127.0.0.1:1: remote error: tls: bad certificate", true},
		{"http: TLS handshake error from 192.0.2.1:1: client sent an HTTP request to an HTTPS server", true},
		{"http: panic serving 127.0.0.1:1", true},
	} {
		out.Reset()
		if l.Print(c.line); (out.Len() > 0) != c.kept {
			t.Errorf("%s: %q", c.line, out.String())
		}
	}
}

func TestSystemdIsTold(t *testing.T) {
	dir, err := os.MkdirTemp("", "tmn")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, name := range []string{filepath.Join(dir, "n"), fmt.Sprintf("@tm-notify-%d", os.Getpid())} {
		ln, err := net.ListenPacket("unixgram", name)
		if err != nil {
			t.Fatal(err)
		}
		if err := notifyReady(name); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 64)
		ln.SetReadDeadline(time.Now().Add(time.Second))
		if n, _, err := ln.ReadFrom(buf); err != nil || string(buf[:n]) != "READY=1" {
			t.Errorf("%s: %q %v", name, buf[:n], err)
		}
		ln.Close()
	}
	if notifyReady("") != nil || notifyReady("vsock:2:1") == nil || notifyReady(filepath.Join(dir, "nobody")) == nil {
		t.Error("a wrong address")
	}
}
