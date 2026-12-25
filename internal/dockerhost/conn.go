package dockerhost

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const dialTime = 60 * time.Second

type Conn struct {
	Base      string
	UserAgent string
	Client    *http.Client
}

func (ep Endpoint) Transport(getenv func(string) string) (*http.Transport, error) {
	if !strings.HasPrefix(ep.Base, "https://") {
		return ep.transport(nil), nil
	}
	cfg, err := ep.tls.config(getenv)
	if err != nil {
		return nil, err
	}
	return ep.transport(cfg), nil
}

func (ep Endpoint) transport(cfg *tls.Config) *http.Transport {
	dialer := &net.Dialer{Timeout: dialTime}
	return &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   cfg,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if ep.Socket != "" {
				return dialer.DialContext(ctx, "unix", ep.Socket)
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}
}

func NewClient(rt http.RoundTripper) *http.Client {
	return &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func ContainerPath(name, tail string) (string, error) {
	if name == "" || name == "." || name == ".." {
		return "", errName
	}
	return "/containers/" + url.PathEscape(name) + tail, nil
}

func (c *Conn) Send(ctx context.Context, method, path, query string) (*http.Response, error) {
	target := c.Base + path
	if query != "" {
		target += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, method, target, http.NoBody)
	if err != nil {
		return nil, errAddress
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.Client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, err
	}
	return resp, nil
}
