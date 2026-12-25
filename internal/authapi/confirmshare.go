package authapi

import (
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func (a *API) ConfirmLimits(c *gate.Call, b confirm.Body) []*gate.Limit { return a.confirmLimits(c, b) }

func (a *API) Confirm(c *gate.Call, action string, b confirm.Body) *gate.Reply {
	return a.check(c, action, b)
}
