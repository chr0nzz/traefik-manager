package traefikctl

import (
	"net/http"
	"strconv"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func Now(c *gate.Call) float64 { return float64(c.Now().UnixNano()) / float64(time.Second) }

func Refusal(c *gate.Call, wait int64) gate.Reply {
	c.Warn().Printf("Traefik restart refused for %s: restart limit reached, retry in %ds", c.Remote(), wait)
	r := gate.JSONReply(429, map[string]any{"ok": false, "code": "restart_rate_limited", "retry_after": wait,
		"error": i18n.Render(&i18n.Spec{ID: "Traefik was restarted several times in a row. Try again in %(seconds)s s.",
			Params: []i18n.Param{{Key: "seconds", Value: wait}}}, c.T())})
	r.Header = http.Header{"Retry-After": {strconv.FormatInt(wait, 10)}}
	return r
}
