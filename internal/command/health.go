package command

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
)

var healthLimit = 3 * time.Second

func dialTargets(network, address string) ([]string, error) {
	if network == "unix" {
		return []string{address}, nil
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	switch host {
	case "", "0.0.0.0":
		return []string{net.JoinHostPort("127.0.0.1", port)}, nil
	case "::":
		return []string{net.JoinHostPort("::1", port), net.JoinHostPort("127.0.0.1", port)}, nil
	}
	return []string{address}, nil
}

func (c *Command) health() int {
	network, address, err := launcher.Bind(c.env)
	if err != nil {
		return c.fail(1, "%v", err)
	}
	targets, err := dialTargets(network, address)
	if err != nil {
		return c.fail(1, "%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), healthLimit)
	defer cancel()
	wantsCertificate := false
	client := http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true, GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
			wantsCertificate = true
			return &tls.Certificate{}, nil
		}}, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var last error
			for _, target := range targets {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, target)
				if err == nil {
					return conn, nil
				}
				last = err
			}
			return nil, last
		}},
	}
	target := url.URL{Scheme: "http", Host: "localhost", Path: "/"}
	if network == "tcp" {
		if _, port, err := net.SplitHostPort(address); err == nil {
			target.Host = net.JoinHostPort("localhost", port)
		}
	}
	ask := func() (int, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return 0, "", err
		}
		req.Header.Set("User-Agent", "traefik-manager-healthcheck")
		resp, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		start, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return resp.StatusCode, string(start), nil
	}
	status, text, err := ask()
	if err == nil && status == http.StatusBadRequest && strings.Contains(text, "HTTP request to an HTTPS server") {
		target.Scheme = "https"
		if status, _, err = ask(); err != nil && wantsCertificate && ctx.Err() == nil {
			return 0
		}
	}
	if err != nil {
		return c.fail(1, "Traefik Manager does not answer on %s: %v", address, err)
	}
	if status >= 400 {
		return c.fail(1, "Traefik Manager answered %d on %s", status, address)
	}
	return 0
}
