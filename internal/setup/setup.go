package setup

import (
	"context"
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var hashPassword = auth.HashPassword

type Random interface {
	TokenHex(n int) string
}

type Routes interface {
	BestEntrypoint(c *gate.Call) string
	OwnDomain(c *gate.Call) string
	HoldEdits(c *gate.Call) (release func(), ok bool)
	WriteOwnRoute(c *gate.Call, in routes.SelfRoute) (problem string)
}

type Docker interface {
	OwnLabels(ctx context.Context) (map[string]string, error)
}

type Git interface {
	Test(ctx context.Context, rem gitbackup.Remote) error
}

type API struct {
	*signin.Sessions
	Pages    *pages.Pages
	Random   Random
	Failures *ratelimit.Failures
	Routes   Routes
	Docker   Docker
	Reach    *reach.Client
	Git      Git
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"setup":                     wizard{a},
		"setup_test_crowdsec":       probe{a: a, ask: a.testCrowdSec, limited: true, hidden: true},
		"setup_test_git":            probe{a: a, ask: a.testGit, limited: true, hidden: true},
		"api_setup_test_connection": probe{a: a, ask: a.testTraefik},
	}
}

type visit struct {
	form   gate.Form
	seen   yamlrt.Map
	locked bool
}

func (a *API) look(v *visit) yamlrt.Map {
	if v.seen == nil {
		s, unreadable := a.Settings.LoadState()
		v.seen, v.locked = s, unreadable != ""
	}
	return v.seen
}

type wizard struct{ a *API }

func (wizard) Prepare(c *gate.Call) bool {
	signin.ReadForm(c)
	f, _ := c.State.(gate.Form)
	c.State = &visit{form: f}
	return true
}

func (w wizard) Limits(c *gate.Call) []*gate.Limit {
	s := w.a.look(c.State.(*visit))
	reset := on(s, "setup_password_reset")
	return []*gate.Limit{
		signin.PasswordFailures(w.a.Failures, func() bool { return !reset }),
		signin.CodeFailures(w.a.Failures, func() bool { return !reset || !asksForCode(s) }),
		signin.PerAddress(c),
	}
}

func (w wizard) Serve(c *gate.Call) gate.Reply {
	a, v := w.a, c.State.(*visit)
	if !c.AuthRequired() {
		return signin.RedirectTo(c, "index")
	}
	s := a.look(v)
	if v.locked {
		c.Error().Printf("Refusing to serve the setup page - %s", a.Settings.Unreadable())
		return c.SetupClosed()
	}
	posted := c.Request().Method == http.MethodPost
	if on(s, "setup_password_reset") {
		if posted {
			return a.reset(c, v)
		}
		return a.resetPage(c, s)
	}
	if closed := closedFor(c, s); closed != nil {
		return *closed
	}
	if posted {
		return a.finish(c, v)
	}
	return a.wizardPage(c, s, "")
}

func closedFor(c *gate.Call, s yamlrt.Map) *gate.Reply {
	to := ""
	switch {
	case on(s, "setup_complete") && on(s, "must_change_password"):
		to = "force_change_password"
	case on(s, "setup_complete"):
		to = "index"
	case passwordSet(c, s) && !signedIn(c):
		to = "login"
	default:
		return nil
	}
	r := signin.RedirectTo(c, to)
	return &r
}

func signedIn(c *gate.Call) bool {
	c.EndOldSession()
	return c.SignedIn()
}

func passwordSet(c *gate.Call, s yamlrt.Map) bool {
	return signin.AdminPassword(c) != "" || on(s, "password_hash")
}

func asksForCode(s yamlrt.Map) bool { return on(s, "otp_enabled") && on(s, "otp_secret") }

var decidedOn = []string{"setup_complete", "setup_password_reset", "must_change_password", "password_hash", "otp_enabled", "otp_secret",
	"auth_enabled", "oidc_enabled", "session_epoch"}

func (a *API) unchanged(seen, now yamlrt.Map) bool {
	if now == nil || a.Settings.Unreadable() != "" {
		return false
	}
	for _, k := range decidedOn {
		if settings.PyRepr(get(seen, k)) != settings.PyRepr(get(now, k)) {
			return false
		}
	}
	return true
}

func tooLate(c *gate.Call) gate.Reply {
	c.Warn().Printf("Setup from %s was not saved, the settings changed while it was sent", c.Remote())
	return signin.RedirectTo(c, "setup")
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
