package main

import (
	"context"
	"io"
	"net/http"
)

const userAgent = "traefik-manager-agent/" + Version

func newOutboundRequest(ctx context.Context, method, target string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	return req, nil
}
