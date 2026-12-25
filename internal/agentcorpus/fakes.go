package agentcorpus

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
	"sort"
	"strings"
	"sync"
	"time"
)

type fake struct {
	name    string
	service *Service
	addr    string
	srv     *http.Server
	mu      sync.Mutex
	calls   map[string]int
	seen    []string
	total   int
	posts   int
	refused int
}

var hidden = map[string]bool{"Accept": true, "Accept-Encoding": true, "Content-Length": true, "Connection": true, "Proxy-Connection": true}

func (f *fake) note(r *http.Request, b []byte) string {
	line := f.name + " " + r.Method + " " + r.URL.RequestURI()
	if r.URL.IsAbs() {
		line = f.name + " " + r.Method + " " + r.URL.String()
	} else if r.Host != f.addr && r.Host != "localhost" {
		line += " | Host: " + r.Host
	}
	for _, k := range sorted(r.Header) {
		if !hidden[k] {
			line += " | " + k + ": " + strings.Join(r.Header[k], ", ")
		}
	}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		line += " | client certificate: " + r.TLS.PeerCertificates[0].Subject.CommonName
	}
	if len(b) > 0 {
		line += " | " + string(b)
	}
	return line
}

func (f *fake) reply(r *http.Request, b []byte) Reply {
	f.mu.Lock()
	defer f.mu.Unlock()
	target := r.URL.RequestURI()
	if r.URL.IsAbs() {
		target = r.URL.String()
	}
	path, _, _ := strings.Cut(target, "?")
	f.seen = append(f.seen, f.note(r, b))
	f.total++
	for _, key := range []string{r.Method + " " + target, r.Method + " " + path, "*"} {
		list := f.service.Script[key]
		if len(list) == 0 {
			continue
		}
		n := f.calls[key]
		f.calls[key]++
		return list[min(n, len(list)-1)]
	}
	return Reply{Status: 404, Body: "404 page not found\n"}
}

func (f *fake) done(r *http.Request, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPost {
		f.posts++
		if code != http.StatusNoContent {
			f.refused++
		}
	}
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	a := f.reply(r, b)
	code := a.Status
	if code == 0 {
		code = http.StatusOK
	}
	if a.Drop || a.Hang {
		code = 0
	}
	defer f.done(r, code)
	if a.Wait > 0 {
		time.Sleep(a.Wait)
	}
	if a.Hang {
		<-r.Context().Done()
		return
	}
	if a.Drop {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
		return
	}
	for k, v := range a.Header {
		w.Header().Set(k, v)
	}
	if a.Cut {
		w.Header().Set("Content-Length", fmt.Sprint(len(a.Body)+100))
	}
	w.WriteHeader(code)
	io.WriteString(w, a.Body)
	if a.Cut {
		panic(http.ErrAbortHandler)
	}
}

func (f *fake) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.seen
	f.seen = nil
	if f.name == "traefik" {
		sort.Strings(out)
	}
	return out
}

func (f *fake) counts() (total, posts, refused int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.total, f.posts, f.refused
}

func startFake(name string, s *Service, root string, keys *certificates) (*fake, error) {
	f := &fake{name: name, service: s, calls: map[string]int{}}
	network, address := "tcp", "127.0.0.1:0"
	if s.Socket != "" {
		network, address = "unix", filepath.Join(root, s.Socket)
	}
	ln, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	f.addr = ln.Addr().String()
	f.srv = &http.Server{Handler: f, ErrorLog: log.New(io.Discard, "", 0)}
	f.srv.SetKeepAlivesEnabled(false)
	if s.TLS {
		cfg := &tls.Config{Certificates: []tls.Certificate{keys.server}}
		if s.ClientCert {
			cfg.ClientAuth, cfg.ClientCAs = tls.RequireAndVerifyClientCert, keys.pool
		}
		ln = tls.NewListener(ln, cfg)
	}
	go f.srv.Serve(ln)
	return f, nil
}

type certificates struct {
	server tls.Certificate
	pool   *x509.CertPool
}

func writeCertificates(dir string) (*certificates, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	serial := int64(0)
	issue := func(name string, parent *x509.Certificate, signer *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey, []byte, []byte, error) {
		serial++
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		tpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
			IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
		if parent == nil {
			parent, signer = tpl, key
			tpl.IsCA, tpl.BasicConstraintsValid, tpl.KeyUsage, tpl.ExtKeyUsage = true, true, x509.KeyUsageCertSign, nil
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &key.PublicKey, signer)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		kb, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		cert, err := x509.ParseCertificate(der)
		return cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), err
	}
	ca, caKey, caPEM, _, err := issue("corpus ca", nil, nil)
	if err != nil {
		return nil, err
	}
	_, _, serverPEM, serverKey, err := issue("corpus server", ca, caKey)
	if err != nil {
		return nil, err
	}
	_, _, clientPEM, clientKey, err := issue("corpus client", ca, caKey)
	if err != nil {
		return nil, err
	}
	for name, b := range map[string][]byte{"ca.crt": caPEM, "client.crt": clientPEM, "client.key": clientKey} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	out := &certificates{pool: x509.NewCertPool()}
	out.pool.AddCert(ca)
	out.server, err = tls.X509KeyPair(bytes.TrimSpace(serverPEM), serverKey)
	return out, err
}
