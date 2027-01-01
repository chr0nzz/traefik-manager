package gate

import (
	"context"
	"net/http"
)

func (g *Gate) Background(ctx context.Context, run func(c *Call)) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/", nil)
	if err != nil {
		return
	}
	c := &Call{q: g.prepare(r)}
	defer c.runDone()
	run(c)
}
