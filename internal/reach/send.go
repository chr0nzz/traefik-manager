package reach

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

type Request struct {
	Method   string
	URL      string
	Header   map[string]string
	Body     []byte
	User     string
	Pass     string
	Auth     bool
	Insecure bool
	Open     bool
	NoBody   bool
	FullName bool
	Strong   bool
	Fresh    bool
	Timeout  time.Duration
	Connect  time.Duration
	Total    time.Duration
	Files    TLSFiles
	MaxBody  int64
	Large    func() bool
}

const smallBody = 1 << 20

var ErrBusy = errors.New("no room for a large answer")

type Sender interface {
	Send(ctx context.Context, r *Request) (*Response, error)
}

const CredentialText = "the username, password or key has characters that cannot be sent"

var secretHeaders = map[string]bool{"authorization": true, "x-api-key": true, "x-gotify-key": true, "access-token": true}

func CheckSecretHeaders(h map[string]string) error {
	for k, v := range h {
		if secretHeaders[strings.ToLower(k)] {
			if _, ok := latin1(v); !ok {
				return &CredentialError{}
			}
		}
	}
	return nil
}

type CredentialError struct{}

func (*CredentialError) Error() string { return CredentialText }

func latin1(s string) ([]byte, bool) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			return nil, false
		}
		out = append(out, byte(r))
	}
	return out, true
}

func BasicAuth(user, pass string) (string, error) {
	u, ok := latin1(user)
	if !ok {
		return "", &CredentialError{}
	}
	p, ok := latin1(pass)
	if !ok {
		return "", &CredentialError{}
	}
	cred := append(append(u, ':'), p...)
	return "Basic " + base64.StdEncoding.EncodeToString(cred), nil
}

func RequestURL(target string) string { return requestURL(target) }

func (r *Request) Prepare() (*http.Request, error) {
	if pyurl.OpenLogin(r.URL) {
		return nil, &CredentialError{}
	}
	r.useLogin()
	req, err := http.NewRequest(r.Method, requestURL(r.URL), bytes.NewReader(r.Body))
	if err != nil {
		return nil, err
	}
	if r.Body == nil {
		req.Body, req.ContentLength = http.NoBody, 0
	}
	if err := CheckSecretHeaders(r.Header); err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	req.Header.Set("Accept", "*/*")
	for k, v := range r.Header {
		if secretHeaders[strings.ToLower(k)] {
			b, _ := latin1(v)
			v = string(b)
		}
		req.Header.Set(k, v)
	}
	if r.Auth {
		h, err := BasicAuth(r.User, r.Pass)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", h)
	}
	return req, nil
}

var ErrTimeout = errors.New("unsupported request timeout")

var sendTimeouts = map[time.Duration]bool{2 * time.Second: true, 3 * time.Second: true, 4 * time.Second: true, 5 * time.Second: true, 8 * time.Second: true, 10 * time.Second: true, 15 * time.Second: true}

type variantKey struct {
	insecure bool
	open     bool
	own      bool
	full     bool
	strong   bool
	timeout  time.Duration
}

func (r *Request) changes() bool {
	return r.Method != "" && r.Method != http.MethodGet && r.Method != http.MethodHead
}

type dialTimeoutKey struct{}

func dialTimeout(ctx context.Context) time.Duration {
	if t, ok := ctx.Value(dialTimeoutKey{}).(time.Duration); ok && t > 0 {
		return t
	}
	return Timeout
}

func (g *HTTPGetter) clientFor(insecure, open, own, full, strong bool, timeout time.Duration) *http.Client {
	if !insecure && !open && !own && !full && !strong && timeout == Timeout {
		return g.Client
	}
	if !sendTimeouts[timeout] {
		return nil
	}
	k := variantKey{insecure: insecure, open: open, own: own, full: full, strong: strong, timeout: timeout}
	g.variantsMu.Lock()
	defer g.variantsMu.Unlock()
	if c := g.variants[k]; c != nil {
		return c
	}
	tr := g.Client.Transport.(*http.Transport).Clone()
	if insecure {
		cfg := tr.TLSClientConfig.Clone()
		cfg.InsecureSkipVerify = true
		tr.TLSClientConfig = cfg
	}
	if open {
		tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			return (&net.Dialer{Timeout: dialTimeout(ctx)}).DialContext(ctx, network, fullAddress(ctx, address))
		}
	}
	if strong {
		tr.TLSClientConfig = g.onlyStrong(tr.TLSClientConfig)
	}
	tr.TLSHandshakeTimeout = timeout
	tr.ResponseHeaderTimeout = timeout
	tr.DisableKeepAlives = own
	c := &http.Client{Transport: tr, CheckRedirect: g.Client.CheckRedirect}
	if g.variants == nil {
		g.variants = map[variantKey]*http.Client{}
	}
	g.variants[k] = c
	return c
}

func (g *HTTPGetter) pick(r *Request, connect, read time.Duration) (*http.Client, error) {
	if r.custom() {
		return g.customFor(r, connect, read)
	}
	if client := g.clientFor(r.Insecure, r.Open, r.changes() || r.Fresh, r.FullName, r.Strong, read); client != nil {
		return client, nil
	}
	return nil, ErrTimeout
}

func (g *HTTPGetter) open(ctx context.Context, r *Request, read func(resp *Response, body io.Reader) error) error {
	req, err := r.Prepare()
	if err != nil {
		return err
	}
	if r.Strong && (r.custom() || !g.mayBeStrong(req.URL)) {
		return &NotStrongError{}
	}
	connect, idle, total := r.limits()
	client, err := g.pick(r, connect, idle)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, dialTimeoutKey{}, connect), total)
	defer cancel()
	if r.FullName {
		ctx = WithFullName(ctx)
	}
	req = g.viaProxy(req.WithContext(ctx))
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusMisdirectedRequest {
		fresh := client
		if !r.custom() {
			fresh = g.clientFor(r.Insecure, r.Open, true, r.FullName, r.Strong, idle)
		}
		resp, err = onceMore(client, fresh, req, resp)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.Reader(resp.Body)
	if r.custom() {
		watched := newIdleReader(resp.Body, idle, cancel)
		defer watched.timer.Stop()
		body = watched
	}
	reason := strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)))
	return read(&Response{Status: resp.StatusCode, Reason: reason, Location: resp.Header.Get("Location"),
		URL: withoutLogin(req.URL), Header: resp.Header, TLS: resp.TLS}, body)
}

func onceMore(kept, fresh *http.Client, req *http.Request, refused *http.Response) (*http.Response, error) {
	refused.Body.Close()
	kept.CloseIdleConnections()
	again := req.Clone(req.Context())
	if req.GetBody != nil {
		body, err := req.GetBody()
		if err != nil {
			return nil, err
		}
		again.Body = body
	}
	again.Close = true
	return fresh.Do(again)
}

func (r *Request) readAll(body io.Reader, limit int64) ([]byte, error) {
	if r.Large == nil || limit <= smallBody {
		return io.ReadAll(io.LimitReader(body, limit))
	}
	b, err := io.ReadAll(io.LimitReader(body, smallBody))
	if err != nil || len(b) < smallBody {
		return b, err
	}
	if !r.Large() {
		return nil, ErrBusy
	}
	parts, left := [][]byte{b}, limit-smallBody
	for left > 0 && err == nil {
		part, n := make([]byte, min(left, smallBody)), 0
		for n < len(part) && err == nil {
			var got int
			got, err = body.Read(part[n:])
			n += got
		}
		parts, left = append(parts, part[:n]), left-int64(n)
	}
	if err == io.EOF {
		err = nil
	}
	return bytes.Join(parts, nil), err
}

func (g *HTTPGetter) Send(ctx context.Context, r *Request) (*Response, error) {
	limit := r.MaxBody
	if limit <= 0 {
		limit = MaxBody
	}
	var out *Response
	err := g.open(ctx, r, func(resp *Response, body io.Reader) error {
		out = resp
		if r.NoBody {
			return nil
		}
		b, err := r.readAll(body, limit+1)
		if err != nil {
			return err
		}
		if int64(len(b)) > limit {
			return ErrTooLarge
		}
		out.Body = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) Send(ctx context.Context, r *Request) (*Response, error) {
	s, ok := c.Getter.(Sender)
	if !ok {
		return nil, errors.New("outbound requests are not available")
	}
	return s.Send(ctx, r)
}
