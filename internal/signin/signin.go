package signin

import (
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Random interface {
	TokenURLSafe(n int) string
}

type API struct {
	*Sessions
	Pages    *pages.Pages
	Random   Random
	Failures *ratelimit.Failures
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"login":                 page{serve: a.login, limits: a.loginLimits},
		"login_otp":             page{serve: a.code, limits: a.codeLimits},
		"logout":                page{serve: a.logout},
		"force_change_password": page{serve: a.forceChange},
	}
}

type page struct {
	serve  func(c *gate.Call, f gate.Form) gate.Reply
	limits func(c *gate.Call) []*gate.Limit
}

func posted(c *gate.Call) bool { return c.Request().Method == http.MethodPost }

func (p page) Prepare(c *gate.Call) bool {
	ReadForm(c)
	return true
}

func (p page) Limits(c *gate.Call) []*gate.Limit {
	if p.limits == nil {
		return nil
	}
	return p.limits(c)
}

func (p page) Serve(c *gate.Call) gate.Reply {
	f, _ := c.State.(gate.Form)
	return p.serve(c, f)
}

func ReadForm(c *gate.Call) {
	if posted(c) {
		f, _ := c.Form()
		c.State = f
	}
}

func RedirectTo(c *gate.Call, endpoint string) gate.Reply {
	target, err := pages.URLFor(c.ScriptRoot(), endpoint)
	if err != nil {
		c.Error().Print(err)
		return flaskjson.ServerError(c)
	}
	return gate.Redirect(target)
}

func get(s yamlrt.Map, key string) any {
	v, _ := s.Get(key)
	return v
}

func on(s yamlrt.Map, key string) bool { return settings.Truthy(get(s, key)) }

func text(s yamlrt.Map, key string) string {
	v, _ := get(s, key).(string)
	return v
}

func (a *API) logout(c *gate.Call, _ gate.Form) gate.Reply {
	c.ClearSession()
	c.Set(AutoTried, true)
	c.Info().Printf("User logged out from %s", c.Remote())
	return RedirectTo(c, "login")
}
