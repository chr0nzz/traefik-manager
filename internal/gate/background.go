package gate

import (
	"context"
	"net/http"
	"net/url"
)

func (g *Gate) Background(ctx context.Context, run func(c *Call)) {
	here := &http.Request{Method: http.MethodGet, URL: &url.URL{Scheme: "http", Host: "127.0.0.1", Path: "/"}, Host: "127.0.0.1", Header: http.Header{}, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Body: http.NoBody}
	c := &Call{q: g.prepare(here.WithContext(ctx))}
	defer c.runDone()
	run(c)
}
