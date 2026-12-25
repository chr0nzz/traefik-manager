package dockerhost

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const handshakeTime = 5 * time.Second

type DirectOptions struct {
	Host      string
	Getenv    func(string) string
	UserAgent string
	Proxy     reach.ProxyFunc
	Past      *Past
}

type Direct struct {
	conn    Conn
	tlsErr  error
	plain   *Conn
	address string
	past    *Past
	stop    []func()
}

func OpenDirect(o DirectOptions) (*Direct, error) {
	ep, err := parseDirect(o.Host, o.Getenv)
	if err != nil {
		return nil, err
	}
	d := &Direct{past: o.Past}
	if d.past == nil {
		d.past = &Past{}
	}
	open := func(base string, t *http.Transport) Conn {
		if ep.Socket == "" {
			t.Proxy = o.Proxy
		}
		d.stop = append(d.stop, t.CloseIdleConnections)
		return Conn{Base: base, UserAgent: o.UserAgent, Client: NewClient(t)}
	}
	if !strings.HasPrefix(ep.Base, "https://") {
		d.conn = open(ep.Base, ep.transport(nil))
		return d, nil
	}
	if asksForTLS(o.Host) {
		d.conn = open(ep.Base, ep.transport(checkedConfig(o.Getenv)))
		return d, nil
	}
	if u, err := url.Parse(ep.Base); err == nil {
		d.address = strings.ToLower(u.Host)
	}
	plain := open("http://"+strings.TrimPrefix(ep.Base, "https://"), ep.transport(nil))
	d.plain, d.conn = &plain, Conn{Base: ep.Base}
	t, err := ep.Transport(o.Getenv)
	if err != nil {
		d.tlsErr = err
		return d, nil
	}
	t.TLSHandshakeTimeout = handshakeTime
	d.conn = open(ep.Base, t)
	return d, nil
}

func (c *Direct) Close() {
	for _, stop := range c.stop {
		stop()
	}
}

func (c *Direct) ask(ctx context.Context, method, path, query string) (int, error) {
	if c.plain == nil {
		return status(ctx, &c.conn, method, path, query)
	}
	err := c.tlsErr
	if err == nil {
		var secured atomic.Bool
		trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
			secured.Store(true)
			c.past.tlsAnswered(c.address)
		}}
		code, failed := status(httptrace.WithClientTrace(ctx, trace), &c.conn, method, path, query)
		if failed == nil {
			return code, nil
		}
		if secured.Load() || ctx.Err() != nil || !maybePlain(failed) {
			return 0, failed
		}
		err = failed
		if refused := c.past.refusesPlain(c.address); refused != nil {
			return 0, refused
		}
	}
	switch refused := c.past.refusesPlain(c.address); refused {
	case nil:
	case errPastBroken:
		return 0, refused
	default:
		return 0, err
	}
	code, failed := status(ctx, c.plain, method, path, query)
	if failed != nil || code == http.StatusBadRequest {
		return 0, err
	}
	c.past.plainAnswered(c.address)
	return code, nil
}

func status(ctx context.Context, conn *Conn, method, path, query string) (int, error) {
	resp, err := conn.Send(ctx, method, path, query)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

func (c *Direct) Inspect(ctx context.Context, container string) (int, error) {
	path, err := ContainerPath(container, "/json")
	if err != nil {
		return 0, err
	}
	return c.ask(ctx, http.MethodGet, path, "")
}

func (c *Direct) Restart(ctx context.Context, container string) (int, error) {
	path, err := ContainerPath(container, "/restart")
	if err != nil {
		return 0, err
	}
	return c.ask(ctx, http.MethodPost, path, "t=10")
}

func (c *Direct) ListAllowed(ctx context.Context) bool {
	code, err := c.ask(ctx, http.MethodGet, "/containers/json", "limit=1")
	return err == nil && code == http.StatusOK
}

func (c *Direct) Reason(err error) string {
	if err == errNoTLSNow || err == errPastBroken || err == c.tlsErr {
		return err.Error()
	}
	return reach.FailureText(err, c.conn.Base, i18n.Null)
}

func UsesTCP(host string) bool {
	host = strings.TrimSpace(host)
	return host != "" && !strings.HasPrefix(host, "unix:") && !strings.HasPrefix(host, "http+unix:")
}

func Unverified(host string, getenv func(string) string) bool {
	ep, err := parseDirect(host, getenv)
	return err == nil && ep.tls.on && !ep.tls.verify && !asksForTLS(host)
}
