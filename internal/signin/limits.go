package signin

import (
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
)

func refused(r gate.Reply) bool { return r.Status == http.StatusOK || r.Failure != "" }

func PerAddress(c *gate.Call) *gate.Limit {
	return &gate.Limit{Limit: ratelimit.Limit{Value: "5 per minute", Key: c.Remote, Methods: []string{http.MethodPost}}}
}

func PasswordFailures(f *ratelimit.Failures, exempt func() bool) *gate.Limit {
	return &gate.Limit{Limit: f.Login(exempt), Deduct: refused, Message: func(c *gate.Call) string {
		return c.T().Gettext("Too many failed sign-in attempts. Try again later.")
	}}
}

func CodeFailures(f *ratelimit.Failures, exempt func() bool) *gate.Limit {
	return &gate.Limit{Limit: f.OTP(exempt), Deduct: refused, Message: func(c *gate.Call) string {
		return c.T().Gettext("Too many failed two-factor codes. Try again later.")
	}}
}

func (a *API) loginLimits(c *gate.Call) []*gate.Limit {
	return []*gate.Limit{PasswordFailures(a.Failures, nil), PerAddress(c)}
}

func (a *API) codeLimits(c *gate.Call) []*gate.Limit {
	return []*gate.Limit{CodeFailures(a.Failures, nil), PerAddress(c)}
}
