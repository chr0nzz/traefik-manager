package signin

import (
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const AutoTried = "oidc_auto_tried"

type Sessions struct {
	Settings *settings.Store
	Notify   *notify.Store
}

type Start struct {
	Epoch    any
	Remember bool
	Extra    map[string]any
	Quiet    bool
	Note     *i18n.Spec
}

func (a *Sessions) Start(c *gate.Call, s Start) error {
	now := c.Now()
	c.ClearSession()
	c.Set("authenticated", true)
	c.Set("last_active", float64(now.UnixNano())/1e9)
	c.Set("login_time", isoTime(now))
	for k, v := range s.Extra {
		c.Set(k, v)
	}
	c.Set("_permanent", s.Remember)
	c.Set("epoch", s.Epoch)
	if !s.Quiet {
		note := s.Note
		if note == nil {
			note = &i18n.Spec{ID: "Login from %(ip)s", Params: []i18n.Param{{Key: "ip", Value: c.Remote()}}}
		}
		a.Notify.Add("info", notify.Translated(note), "security", true)
	}
	return a.closeResetWindow(c)
}

func (a *Sessions) closeResetWindow(c *gate.Call) error {
	if !on(a.Settings.Load(), "setup_password_reset") {
		return nil
	}
	if err := a.Settings.Update(settings.Changes{{Key: "setup_password_reset", Value: false}}); err != nil {
		return err
	}
	c.Warn().Print("Password reset window closed after a successful sign-in")
	return nil
}

func isoTime(t time.Time) string {
	layout := "2006-01-02T15:04:05.000000-07:00"
	if t.Nanosecond()/1000 == 0 {
		layout = "2006-01-02T15:04:05-07:00"
	}
	return t.UTC().Format(layout)
}

func Epoch(s yamlrt.Map) any { return number(get(s, "session_epoch")) }

func number(v any) any {
	if !settings.Truthy(v) {
		return int64(0)
	}
	if n, ok := v.(int64); ok {
		return n
	}
	if b, ok := v.(bool); ok && b {
		return int64(1)
	}
	return v
}

func sameEpoch(a, b any) bool {
	x, ok := new(big.Int).SetString(settings.PyStr(number(a)), 10)
	y, ok2 := new(big.Int).SetString(settings.PyStr(number(b)), 10)
	return ok && ok2 && x.Cmp(y) == 0
}

func SafeNext(c *gate.Call, next string) string { return safeNext(c.ScriptRoot(), next) }

func safeNext(root, next string) string {
	next = settings.PyStrip(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, next))
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		home, _ := pages.URLFor(root, "index")
		return home
	}
	if root != "" && next != root && !strings.HasPrefix(next, root+"/") {
		return root + next
	}
	return next
}

func AdminPassword(c *gate.Call) string { return settings.PyStrip(c.Getenv("ADMIN_PASSWORD")) }

type Ways struct {
	Local        bool
	OIDC         bool
	ProviderName string
	auto         bool
}

func WaysOn(c *gate.Call, s yamlrt.Map) Ways {
	return Ways{Local: c.AuthEnabled(), OIDC: on(s, "oidc_enabled"), ProviderName: settings.PyStr(get(s, "oidc_display_name")),
		auto: on(s, "oidc_auto_login")}
}

func (w Ways) GoesToProvider(c *gate.Call) bool {
	if c.Request().Method != http.MethodGet || !w.OIDC || !w.auto {
		return false
	}
	if v, _ := c.Query("auto"); v == "0" {
		return false
	}
	return !settings.Truthy(c.Get(AutoTried))
}

func TemporaryPassword(c *gate.Call, s yamlrt.Map) bool {
	return on(s, "must_change_password") && AdminPassword(c) == ""
}
