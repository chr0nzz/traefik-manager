package launcher

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
)

type TLSFiles struct {
	Cert, Key, ClientCAs string
	ClientAuth           tls.ClientAuthType
}

type tlsFiles struct {
	TLSFiles
	info, warn *log.Logger

	mu    sync.Mutex
	stamp string
	cfg   *tls.Config
}

func openTLS(files TLSFiles, info, warn *log.Logger) (*tlsFiles, error) {
	if files.Key == "" {
		files.Key = files.Cert
	}
	t := &tlsFiles{TLSFiles: files, info: info, warn: warn}
	t.stamp = t.now()
	cfg, err := t.load()
	t.cfg = cfg
	return t, err
}

func (t *tlsFiles) now() string {
	var b strings.Builder
	for _, path := range []string{t.Cert, t.Key, t.ClientCAs} {
		if path == "" {
			continue
		}
		if fi, err := os.Stat(path); err != nil {
			fmt.Fprintf(&b, "%v;", err)
		} else {
			inode := uint64(0)
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				inode = st.Ino
			}
			fmt.Fprintf(&b, "%d %d %d;", fi.ModTime().UnixNano(), fi.Size(), inode)
		}
	}
	return b.String()
}

func (t *tlsFiles) load() (*tls.Config, error) {
	cert, err := os.ReadFile(t.Cert)
	if err != nil {
		return nil, fmt.Errorf("cannot read the certificate: %w", err)
	}
	key, err := os.ReadFile(t.Key)
	if err != nil {
		return nil, fmt.Errorf("cannot read the key: %w", err)
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return nil, fmt.Errorf("cannot use the certificate %s with the key %s: %w", t.Cert, t.Key, err)
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}, ClientAuth: t.ClientAuth}
	if t.ClientCAs != "" {
		raw, err := os.ReadFile(t.ClientCAs)
		if err != nil {
			return nil, fmt.Errorf("cannot read the CA certificates: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(raw) {
			return nil, fmt.Errorf("no certificate in %s", t.ClientCAs)
		}
		cfg.ClientCAs = pool
		pair.Certificate = withIssuers(pair.Certificate, raw)
	}
	cfg.Certificates = []tls.Certificate{pair}
	return cfg, nil
}

func withIssuers(chain [][]byte, authorities []byte) [][]byte {
	if len(chain) != 1 {
		return chain
	}
	var known []*x509.Certificate
	for block, rest := pem.Decode(authorities); block != nil; block, rest = pem.Decode(rest) {
		if c, err := x509.ParseCertificate(block.Bytes); err == nil {
			known = append(known, c)
		}
	}
	last, err := x509.ParseCertificate(chain[0])
	for err == nil {
		var issuer *x509.Certificate
		for _, c := range known {
			if bytes.Equal(c.RawSubject, last.RawIssuer) && !bytes.Equal(c.RawSubject, c.RawIssuer) && last.CheckSignatureFrom(c) == nil {
				issuer = c
			}
		}
		if issuer == nil || len(chain) > len(known) {
			break
		}
		chain, last = append(chain, issuer.Raw), issuer
	}
	return chain
}

func (t *tlsFiles) current(*tls.ClientHelloInfo) (*tls.Config, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	stamp := t.now()
	if stamp == t.stamp {
		return t.cfg, nil
	}
	t.stamp = stamp
	cfg, err := t.load()
	if err != nil {
		t.warn.Printf("The changed HTTPS files are not used, the ones from before stay: %v", err)
		return t.cfg, nil
	}
	t.cfg = cfg
	t.info.Printf("Read the changed HTTPS files again")
	return cfg, nil
}

func (t *tlsFiles) listen(ln net.Listener) net.Listener {
	return tls.NewListener(ln, &tls.Config{MinVersion: tls.VersionTLS12, GetConfigForClient: t.current})
}

type withoutHealthChecks struct{ out io.Writer }

func (w withoutHealthChecks) Write(b []byte) (int, error) {
	_, rest, found := bytes.Cut(b, []byte("TLS handshake error from "))
	local := bytes.HasPrefix(rest, []byte("127.0.0.1:")) || bytes.HasPrefix(rest, []byte("[::1]:"))
	if found && local && (bytes.Contains(rest, []byte("client sent an HTTP request to an HTTPS server")) || bytes.Contains(rest, []byte("client didn't provide a certificate"))) {
		return len(b), nil
	}
	return w.out.Write(b)
}

func notifyReady(socket string) error {
	if socket == "" {
		return nil
	}
	if socket[0] != '/' && socket[0] != '@' {
		return errors.New("NOTIFY_SOCKET is not an address")
	}
	conn, err := net.Dial("unixgram", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Write([]byte("READY=1"))
	return err
}
