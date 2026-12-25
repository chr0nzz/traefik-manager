package signin

import (
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	codeTries    = 5
	codeWait     = 600 * time.Second
	codeTriesKey = "otp-attempts/"
)

func (a *API) askForCode(c *gate.Call, s yamlrt.Map, remember bool, next string) {
	c.ClearSession()
	c.Set("otp_pending", true)
	c.Set("otp_remember", remember)
	c.Set("otp_next", next)
	c.Set("otp_must_change", on(s, "must_change_password"))
	c.Set("otp_setup_complete", on(s, "setup_complete"))
	c.Set("otp_epoch", Epoch(s))
	c.Set("otp_nonce", a.Random.TokenURLSafe(18))
	c.Set("otp_started", c.Now().Unix())
}

var verifyCode = auth.VerifyTOTP

func triesKey(c *gate.Call) string { return codeTriesKey + settings.PyStr(c.Get("otp_nonce")) }

func codeExpired(c *gate.Call) bool {
	started, ok := c.Session().Int("otp_started")
	if !ok || !settings.Truthy(c.Get("otp_nonce")) {
		return true
	}
	now := float64(c.Now().UnixNano()) / 1e9
	return now-float64(started) > codeWait.Seconds() || c.Rates().Get(triesKey(c)) >= codeTries
}

func (a *API) startAgain(c *gate.Call, message string) gate.Reply {
	c.ClearSession()
	c.Flash("error", message)
	return RedirectTo(c, "login")
}

func validCode(c *gate.Call, secret, code string) bool {
	if !auth.ValidTOTPSecret(secret) {
		c.Error().Print("OTP verify error - secret may be corrupt")
		return false
	}
	return verifyCode(secret, code, c.Now())
}

func (a *API) code(c *gate.Call, f gate.Form) gate.Reply {
	if !settings.Truthy(c.Get("otp_pending")) {
		return RedirectTo(c, "login")
	}
	if codeExpired(c) {
		return a.startAgain(c, c.T().Gettext("Your sign-in expired. Enter your password again."))
	}
	s := a.Settings.Load()
	message := ""
	if posted(c) {
		if refusal := c.CSRFRefusal(); refusal != nil {
			return *refusal
		}
		key := triesKey(c)
		tries, expires := c.Rates().IncrExpires(key, codeWait, 1)
		if tries <= codeTries && validCode(c, text(s, "otp_secret"), settings.PyStrip(f.Get("code"))) {
			if !sameEpoch(c.Get("otp_epoch"), Epoch(s)) {
				c.Rates().Release(key, expires)
				c.Warn().Printf("OTP sign-in from %s abandoned, the password changed after the password step", c.Remote())
				return a.startAgain(c, c.T().Gettext("Your password was changed while you were signing in. Sign in again."))
			}
			c.Rates().Clear(key)
			return a.codeAccepted(c, s)
		}
		c.Warn().Printf("Failed OTP attempt from %s", c.Remote())
		if tries >= codeTries {
			r := a.startAgain(c, c.T().Gettext("Too many wrong codes. Enter your password again."))
			if tries == codeTries {
				r.Failure = "otp"
			}
			return r
		}
		message = c.T().Gettext("Invalid code. Please try again.")
	}
	return a.Pages.Reply(c, pages.NewCode(a.Pages.Common(c, s), message))
}

func (a *API) codeAccepted(c *gate.Call, s yamlrt.Map) gate.Reply {
	remember := !c.Session().Has("otp_remember") || settings.Truthy(c.Get("otp_remember"))
	mustChange := settings.Truthy(c.Get("otp_must_change"))
	setupComplete := settings.Truthy(c.Get("otp_setup_complete"))
	next := c.Session().Str("otp_next")
	if err := a.Start(c, Start{Epoch: Epoch(s), Remember: remember}); err != nil {
		return flaskjson.ServerError(c)
	}
	c.Info().Printf("Successful OTP login from %s", c.Remote())
	if mustChange {
		return changeFirst(c, setupComplete)
	}
	return gate.Redirect(SafeNext(c, next))
}
