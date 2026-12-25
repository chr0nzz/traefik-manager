package reach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	maxCustomClients = 4
	maxTLSFile       = 4 << 20
	maxCustomTimeout = 120 * time.Second
	minCustomTotal   = 60 * time.Second
)

type TLSFiles struct {
	Cert string
	Key  string
	CA   string
}

type fileStamp struct {
	inode, size, mtime int64
}

type customKey struct {
	files          TLSFiles
	stamps         [3]fileStamp
	insecure, open bool
	connect, read  time.Duration
}

type customClient struct {
	key    customKey
	client *http.Client
}

type idleTimeoutError struct{}

func (idleTimeoutError) Error() string   { return "timeout reading body" }
func (idleTimeoutError) Timeout() bool   { return true }
func (idleTimeoutError) Temporary() bool { return true }

func (r *Request) custom() bool { return r.Connect > 0 || r.Files != (TLSFiles{}) }

func wholeSeconds(d time.Duration) bool {
	return d >= time.Second && d <= maxCustomTimeout && d%time.Second == 0
}

func (r *Request) limits() (connect, read, total time.Duration) {
	read = r.Timeout
	if read <= 0 {
		read = Timeout
	}
	connect = r.Connect
	if connect <= 0 {
		connect = read
	}
	total = 2 * read
	if r.custom() {
		total = max(minCustomTotal, connect+4*read)
	}
	if r.Total > 0 {
		total = r.Total
	}
	return connect, read, total
}

func stampOf(path string) fileStamp {
	if path == "" {
		return fileStamp{}
	}
	st, err := os.Stat(path)
	if err != nil {
		return fileStamp{inode: -1}
	}
	return fileStamp{inode: inodeOf(st), size: st.Size(), mtime: st.ModTime().UnixNano()}
}

func caPool(path string) (*x509.CertPool, error) {
	files := []string{path}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		if files, err = filepath.Glob(filepath.Join(globEscape(path), "*")); err != nil {
			return nil, err
		}
	}
	pool, found := x509.NewCertPool(), false
	for _, f := range files {
		pem, err := fileio.ReadRegular(f, maxTLSFile)
		if err != nil {
			if len(files) == 1 && f == path {
				return nil, fmt.Errorf("CA certificate: %w", err)
			}
			continue
		}
		found = pool.AppendCertsFromPEM(pem) || found
	}
	if !found {
		return nil, fmt.Errorf("no CA certificate in %s", path)
	}
	return pool, nil
}

func globEscape(p string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(p)
}

func (f TLSFiles) Apply(cfg *tls.Config) error {
	if f.CA != "" {
		pool, err := caPool(f.CA)
		if err != nil {
			return err
		}
		cfg.RootCAs = pool
	}
	if f.Cert == "" {
		return nil
	}
	cert, err := fileio.ReadRegular(f.Cert, maxTLSFile)
	if err != nil {
		return fmt.Errorf("client certificate: %w", err)
	}
	key := cert
	if f.Key != "" {
		if key, err = fileio.ReadRegular(f.Key, maxTLSFile); err != nil {
			return fmt.Errorf("client key: %w", err)
		}
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return errors.New("the client certificate and key do not load")
	}
	cfg.Certificates = []tls.Certificate{pair}
	return nil
}

func (g *HTTPGetter) customFor(r *Request, connect, read time.Duration) (*http.Client, error) {
	if !wholeSeconds(connect) || !wholeSeconds(read) {
		return nil, ErrTimeout
	}
	files := r.Files
	if !strings.HasPrefix(strings.ToLower(r.URL), "https:") {
		files = TLSFiles{}
	}
	k := customKey{files: files, stamps: [3]fileStamp{stampOf(files.Cert), stampOf(files.Key), stampOf(files.CA)},
		insecure: r.Insecure, open: r.Open, connect: connect, read: read}
	g.variantsMu.Lock()
	defer g.variantsMu.Unlock()
	for i, c := range g.customs {
		if c.key == k {
			copy(g.customs[1:i+1], g.customs[:i])
			g.customs[0] = c
			return c.client, nil
		}
	}
	tr := g.Client.Transport.(*http.Transport).Clone()
	cfg := tr.TLSClientConfig.Clone()
	cfg.InsecureSkipVerify = r.Insecure
	if err := files.Apply(cfg); err != nil {
		return nil, err
	}
	tr.TLSClientConfig = cfg
	if r.Open {
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{Timeout: dialTimeout(ctx)}).DialContext(ctx, network, fullAddress(ctx, address))
		}
	}
	tr.TLSHandshakeTimeout = connect
	tr.ResponseHeaderTimeout = read
	tr.DisableKeepAlives = true
	client := &http.Client{Transport: tr, CheckRedirect: g.Client.CheckRedirect}
	g.customs = append([]customClient{{k, client}}, g.customs...)
	if len(g.customs) > maxCustomClients {
		g.customs[maxCustomClients].client.CloseIdleConnections()
		g.customs = g.customs[:maxCustomClients]
	}
	return client, nil
}

type idleReader struct {
	r     io.Reader
	idle  time.Duration
	timer *time.Timer
	fired chan struct{}
}

func newIdleReader(r io.Reader, idle time.Duration, cancel context.CancelFunc) *idleReader {
	fired := make(chan struct{})
	return &idleReader{r: r, idle: idle, fired: fired, timer: time.AfterFunc(idle, func() { close(fired); cancel() })}
}

func (i *idleReader) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	select {
	case <-i.fired:
		if err != nil {
			return n, idleTimeoutError{}
		}
	default:
		if n > 0 && i.timer.Stop() {
			i.timer.Reset(i.idle)
		}
	}
	return n, err
}

type Streamer interface {
	Stream(ctx context.Context, r *Request, read func(resp *Response, body io.Reader) error) error
}

func (g *HTTPGetter) Stream(ctx context.Context, r *Request, read func(resp *Response, body io.Reader) error) error {
	target := r.URL
	secret := r.Auth
	for k := range r.Header {
		secret = secret || secretHeaders[strings.ToLower(k)]
	}
	if secret {
		return errors.New("credentials are not sent with a followed request")
	}
	for range MaxRedirectHops + 1 {
		if !strings.HasPrefix(target, "https://") {
			return &BlockedError{Spec: notAllowed(target)}
		}
		hop := *r
		hop.URL = target
		next := ""
		err := g.open(ctx, &hop, func(resp *Response, body io.Reader) error {
			if !redirects[resp.Status] || resp.Location == "" {
				return read(resp, body)
			}
			to, ok := Join(target, resp.Location)
			if !ok {
				return &BlockedError{Spec: notAllowed(resp.Location)}
			}
			next = to
			return nil
		})
		if err != nil || next == "" {
			return err
		}
		target = next
	}
	return &BlockedError{Spec: tooManyRedirects(r.URL)}
}

func (c *Client) Stream(ctx context.Context, r *Request, read func(resp *Response, body io.Reader) error) error {
	s, ok := c.Getter.(Streamer)
	if !ok {
		return errors.New("outbound downloads are not available")
	}
	return s.Stream(ctx, r, read)
}
