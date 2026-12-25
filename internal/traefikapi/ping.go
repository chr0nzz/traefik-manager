package traefikapi

import (
	"context"
	"math"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func (c *Client) skipVerify() bool {
	v := strings.ToLower(c.Getenv("TRAEFIK_INSECURE_SKIP_VERIFY"))
	return v == "true" || v == "1" || v == "yes"
}

func (c *Client) Ping(ctx context.Context, clock func() float64) (ms int64, up bool, err error) {
	s := c.Settings.Load()
	base := settings.PyStr(get(s, "traefik_api_url"))
	if settings.SafeAPIURLTo(base, c.Warn) == "" {
		c.Error.Printf("traefik_api_url failed safety check")
		return 0, false, nil
	}
	if !reach.Usable(base + "/ping") {
		return 0, false, nil
	}
	user, pass := settings.PyStr(get(s, "traefik_api_user")), settings.PyStr(get(s, "traefik_api_password"))
	start := clock()
	resp, sendErr := c.Reach.Send(ctx, &reach.Request{Method: "GET", URL: base + "/ping", Timeout: Timeout, NoBody: true,
		Auth: user != "" && pass != "", User: user, Pass: pass, Open: true, Insecure: c.skipVerify()})
	if sendErr != nil || resp.Status != 200 {
		return 0, false, nil
	}
	return int64(math.RoundToEven((clock() - start) * 1000)), true, nil
}
