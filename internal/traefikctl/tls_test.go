package traefikctl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
)

type issuer struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func pemFile(t *testing.T, path, kind string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (i *issuer) issue(t *testing.T, name, dir, file string, ca bool) *issuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: ca, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	by := i
	if by == nil {
		by = &issuer{c, key}
	}
	der, err := x509.CreateCertificate(rand.Reader, c, by.cert, &key.PublicKey, by.key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := x509.ParseCertificate(der)
	private, _ := x509.MarshalECPrivateKey(key)
	pemFile(t, filepath.Join(dir, file+".pem"), "CERTIFICATE", der)
	if file == "cert" {
		pemFile(t, filepath.Join(dir, "key.pem"), "EC PRIVATE KEY", private)
	}
	return &issuer{parsed, key}
}

func overTLS(t *testing.T, f http.Handler) (address, certs string) {
	t.Helper()
	certs = t.TempDir()
	ca := (*issuer)(nil).issue(t, "made-up CA", certs, "ca", true)
	server := ca.issue(t, "made-up server", certs, "server", false)
	ca.issue(t, "made-up client", certs, "cert", false)
	pool := x509.NewCertPool()
	pool.AddCert(ca.cert)
	srv := httptest.NewUnstartedServer(f)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool,
		Certificates: []tls.Certificate{{Certificate: [][]byte{server.cert.Raw}, PrivateKey: server.key}}}
	srv.Config.ErrorLog = (&logged{}).at("")
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String(), certs
}

func TestDockerOverTLS(t *testing.T) {
	f := newFake(map[string]func(http.ResponseWriter, *http.Request){restartURL: say(204, ""), listURL: say(200, `[{"Names":["/edge"],"Labels":{"traefik-manager.role":"traefik"}}]`),
		"GET /containers/traefik/json": say(200, "{}")})
	addr, certs := overTLS(t, f)
	home := t.TempDir()
	if err := os.CopyFS(filepath.Join(home, ".docker"), os.DirFS(certs)); err != nil {
		t.Fatal(err)
	}
	otherCA := t.TempDir()
	os.CopyFS(otherCA, os.DirFS(certs))
	os.Remove(filepath.Join(otherCA, "ca.pem"))
	(*issuer)(nil).issue(t, "another CA", otherCA, "ca", true)
	noKey := t.TempDir()
	os.CopyFS(noKey, os.DirFS(certs))
	os.Remove(filepath.Join(noKey, "key.pem"))
	noCA := t.TempDir()
	os.CopyFS(noCA, os.DirFS(certs))
	os.Remove(filepath.Join(noCA, "ca.pem"))
	for _, c := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"tcp", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": certs}, true},
		{"https", map[string]string{"DOCKER_HOST": "https://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": certs}, true},
		{"no scheme", map[string]string{"DOCKER_HOST": addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": certs}, true},
		{"home folder", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "HOME": home}, true},
		{"no folder at all", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1"}, false},
		{"another CA", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": otherCA}, false},
		{"not verified, like the Docker tools", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_CERT_PATH": otherCA}, true},
		{"not verified, but a CA bundle is set", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_CERT_PATH": certs, "REQUESTS_CA_BUNDLE": filepath.Join(otherCA, "ca.pem")}, false},
		{"no client key", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": noKey}, false},
		{"no CA file", map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": noCA}, false},
		{"https without files", map[string]string{"DOCKER_HOST": "https://" + addr}, false},
		{"https with a bundle, no client certificate", map[string]string{"DOCKER_HOST": "https://" + addr, "REQUESTS_CA_BUNDLE": filepath.Join(certs, "ca.pem")}, false},
		{"plain text to a TLS port", map[string]string{"DOCKER_HOST": "http://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": certs}, false},
	} {
		before := len(f.requests())
		var logs logged
		got := control(c.env).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) == nil
		if got != c.want {
			t.Errorf("host, %s: %v, want %v\n%s", c.name, got, c.want, logs.text())
		}
		if !c.want && len(f.requests()) != before {
			t.Errorf("host, %s: a refused connection still sent %v", c.name, f.requests()[before:])
		}
		d, err := dockerhost.OpenDirect(dockerhost.DirectOptions{Host: c.env["DOCKER_HOST"], Getenv: func(k string) string { return c.env[k] }})
		code := 0
		if err == nil {
			code, err = d.Inspect(context.Background(), "traefik")
			d.Close()
		}
		if (err == nil && code == 200) != c.want {
			t.Errorf("agent, %s: %d %v", c.name, code, err)
		}
	}
	env := map[string]string{"DOCKER_HOST": "tcp://" + addr, "DOCKER_TLS_VERIFY": "1", "DOCKER_CERT_PATH": certs}
	var logs logged
	if got := control(env).ReadLabels(context.Background(), logs.at(""), logs.at("")); !reflect.DeepEqual(got, map[string]string{"TRAEFIK_CONTAINER": "edge"}) {
		t.Errorf("labels over TLS: %v", got)
	}
	if !control(env).ProxyTooOpen(context.Background()) {
		t.Error("the check for an open proxy does not use TLS")
	}
}
