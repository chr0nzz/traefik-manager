package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Stub struct {
	Root     string
	Addr     string
	CAFile   string
	server   *http.Server
	ln       net.Listener
	caCert   *x509.Certificate
	caKey    *ecdsa.PrivateKey
	mu       sync.Mutex
	certs    map[string]*tls.Certificate
	external map[string]int
	agent    *httputil.ReverseProxy
}

func (s *Stub) UseAgent(address, key string) error {
	if address == "" {
		return nil
	}
	to, err := url.Parse(address)
	if err != nil || to.Host == "" {
		return errors.New("-agent is not an address")
	}
	s.agent = &httputil.ReverseProxy{ErrorLog: log.New(io.Discard, "", 0), Rewrite: func(r *httputil.ProxyRequest) {
		path := strings.TrimPrefix(r.In.URL.EscapedPath(), "/_/agent")
		plain, _ := url.PathUnescape(path)
		r.Out.URL = &url.URL{Scheme: to.Scheme, Host: to.Host, Path: plain, RawPath: path, RawQuery: r.In.URL.RawQuery}
		r.Out.Host = to.Host
		if r.In.Header.Get("X-Api-Key") != "" {
			r.Out.Header.Set("X-Api-Key", key)
		}
	}}
	return nil
}

func startStub(root, caFile string) (*Stub, error) { return startStubOn("127.0.0.1:0", root, caFile) }

func startStubOn(address, root, caFile string) (*Stub, error) {
	s := &Stub{Root: root, CAFile: caFile, certs: map[string]*tls.Certificate{}, external: map[string]int{}}
	if err := s.makeCA(); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	s.ln = ln
	s.Addr = ln.Addr().String()
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go s.server.Serve(ln)
	return s, nil
}

func (s *Stub) Close() {
	s.server.Close()
}

func (s *Stub) URL() string { return "http://" + s.Addr }

func (s *Stub) makeCA() error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "TM contract stub CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	s.caCert, s.caKey = cert, key
	return os.WriteFile(s.CAFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
}

func (s *Stub) leaf(host string) (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.certs[host]; ok {
		return c, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		DNSNames:     []string{host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tpl.DNSNames = nil
		tpl.IPAddresses = []net.IP{ip}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, s.caCert, &key.PublicKey, s.caKey)
	if err != nil {
		return nil, err
	}
	c := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	s.certs[host] = c
	return c, nil
}

func (s *Stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.connect(w, r)
		return
	}
	if r.URL.IsAbs() && r.URL.Host != s.Addr {
		s.serveExternal(w, r, "http", r.URL.Host)
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, "/_/"); ok {
		name, sub, _ := strings.Cut(rest, "/")
		if name == "" || strings.ContainsAny(name, ".\\") {
			http.NotFound(w, r)
			return
		}
		if name == "agent" && s.agent != nil {
			s.agent.ServeHTTP(w, r)
			return
		}
		s.serveFileMethod(w, r.Method, filepath.Join(s.Root, "services", name), "/"+sub)
		return
	}
	s.serveFileMethod(w, r.Method, filepath.Join(s.Root, "traefik-api"), strings.TrimPrefix(r.URL.Path, "/api"))
}

func (s *Stub) serveFileMethod(w http.ResponseWriter, method, dir, p string) {
	if method != http.MethodGet && method != http.MethodHead {
		clean := path.Clean("/" + p)
		base := filepath.Join(dir, filepath.FromSlash(clean))
		if rel, err := filepath.Rel(dir, base); err == nil && !strings.HasPrefix(rel, "..") {
			if data, err := os.ReadFile(base + "." + method + ".json"); err == nil {
				w.Header().Set("Content-Type", "application/json")
				w.Write(data)
				return
			}
		}
	}
	s.serveFile(w, dir, p)
}

func (s *Stub) connect(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijack", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	rw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n")
	rw.Flush()
	cert, err := s.leaf(host)
	if err != nil {
		return
	}
	tconn := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{*cert}, NextProtos: []string{"http/1.1"}})
	if err := tconn.Handshake(); err != nil {
		return
	}
	br := bufio.NewReader(tconn)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		rec := &bufferedResponse{header: http.Header{}}
		s.serveExternal(rec, req, "https", host)
		io.Copy(io.Discard, req.Body)
		if err := rec.writeTo(tconn); err != nil {
			return
		}
		if req.Close {
			return
		}
	}
}

func (s *Stub) serveExternal(w http.ResponseWriter, r *http.Request, scheme, host string) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	s.mu.Lock()
	s.external[scheme+"://"+host+r.URL.Path]++
	s.mu.Unlock()
	if host == oidcHost {
		s.serveOIDC(w, r)
		return
	}
	dir := filepath.Join(s.Root, "external", host)
	if _, err := os.Stat(dir); err != nil {
		http.Error(w, "contract stub: no network", http.StatusBadGateway)
		return
	}
	s.serveFileMethod(w, r.Method, dir, r.URL.Path)
}

func (s *Stub) serveFile(w http.ResponseWriter, dir, p string) {
	clean := path.Clean("/" + p)
	if clean == "/" {
		clean = "/index"
	}
	base := filepath.Join(dir, filepath.FromSlash(clean))
	rel, err := filepath.Rel(dir, base)
	if err != nil || strings.HasPrefix(rel, "..") {
		http.NotFound(w, nil)
		return
	}
	for _, ext := range []string{".json", ".txt", ""} {
		data, err := os.ReadFile(base + ext)
		if err != nil {
			continue
		}
		switch ext {
		case ".json":
			w.Header().Set("Content-Type", "application/json")
		case ".txt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		default:
			ct := mime.TypeByExtension(filepath.Ext(base))
			if ct == "" {
				ct = "text/plain; charset=utf-8"
			}
			w.Header().Set("Content-Type", ct)
		}
		w.Write(data)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, "404 page not found\n")
}

func (s *Stub) ExternalCalls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.external))
	for k := range s.external {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type bufferedResponse struct {
	header http.Header
	status int
	body   []byte
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	b.body = append(b.body, p...)
	return len(p), nil
}

func (b *bufferedResponse) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferedResponse) writeTo(w io.Writer) error {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	resp := &http.Response{
		StatusCode:    b.status,
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        b.header,
		ContentLength: int64(len(b.body)),
		Body:          io.NopCloser(strings.NewReader(string(b.body))),
	}
	if resp.Header.Get("Content-Type") == "" {
		resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	err := resp.Write(w)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}
