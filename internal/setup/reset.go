package setup

import (
	"path/filepath"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (a *API) resetPage(c *gate.Call, s yamlrt.Map) gate.Reply {
	a.detect(c, s)
	return a.resetForm(c, s, "")
}

func (a *API) resetForm(c *gate.Call, s yamlrt.Map, message string) gate.Reply {
	p := pages.NewReset(a.Pages.Common(c, s), message)
	p.OTPRequired = asksForCode(s)
	return a.Pages.Reply(c, p)
}

func (a *API) reset(c *gate.Call, v *visit) gate.Reply {
	s := v.seen
	if refusal := c.CSRFRefusal(); refusal != nil {
		return *refusal
	}
	switch {
	case signin.AdminPassword(c) != "":
		return a.closeReset(c, "ADMIN_PASSWORD is set, so a password saved here would never be used. Change that variable and restart instead.",
			c.T().Gettext("ADMIN_PASSWORD is set, so a password saved here would never be used. Change that variable and restart instead."))
	case !c.AuthEnabled():
		return a.closeReset(c, "Local password login is turned off. Sign in with your identity provider.",
			c.T().Gettext("Local password login is turned off. Sign in with your identity provider."))
	}
	password := v.form.Get("password")
	if message := a.resetProblem(c, s, v.form, password); message != "" {
		return a.resetForm(c, s, message)
	}
	hash, err := hashPassword(password)
	if err != nil {
		return flaskjson.ServerError(c)
	}
	epoch, saved, err := a.Settings.BumpSessionEpochIf(func(now yamlrt.Map) settings.Changes {
		if !a.unchanged(s, now) {
			return nil
		}
		return settings.Changes{{Key: "password_hash", Value: hash}, {Key: "must_change_password", Value: false},
			{Key: "setup_password_reset", Value: false}}
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	if !saved {
		return tooLate(c)
	}
	if err := a.Start(c, signin.Start{Epoch: epoch, Quiet: true}); err != nil {
		return flaskjson.ServerError(c)
	}
	c.Warn().Printf("Password reset completed from %s", c.Remote())
	return signin.RedirectTo(c, "index")
}

func (a *API) closeReset(c *gate.Call, reason, shown string) gate.Reply {
	if err := a.Settings.Update(settings.Changes{{Key: "setup_password_reset", Value: false}}); err != nil {
		return flaskjson.ServerError(c)
	}
	c.Warn().Printf("Password reset refused from %s: %s", c.Remote(), reason)
	c.Flash("error", shown)
	return signin.RedirectTo(c, "login")
}

func (a *API) resetProblem(c *gate.Call, s yamlrt.Map, f gate.Form, password string) string {
	if !signin.PasswordMatches(f.Get("current"), text(s, "password_hash"), "") {
		c.Warn().Printf("Password reset with a wrong temporary password from %s", c.Remote())
		return c.T().Gettext("Enter the temporary password printed by the reset command.")
	}
	if on(s, "otp_enabled") && !(on(s, "otp_secret") && auth.ValidTOTPSecret(text(s, "otp_secret"))) {
		c.Error().Printf("Password reset refused from %s - two-factor is enabled but its secret could not be decrypted. "+
			"Run reset-password again with --disable-otp, or restore %s or OTP_ENCRYPTION_KEY", c.Remote(),
			filepath.Join(filepath.Dir(a.Settings.Path), auth.OTPKeyFile))
		return c.T().Gettext("Two-factor authentication is on, but its secret cannot be read, so the code cannot be checked. " +
			"Run the reset command again with --disable-otp to turn it off, or restore the secret encryption key.")
	}
	if message := signin.PasswordError(c.T(), password); message != "" {
		return message
	}
	if password != f.Get("confirm") {
		return c.T().Gettext("Passwords do not match.")
	}
	if asksForCode(s) && !a.codeFits(c, text(s, "otp_secret"), settings.PyStrip(f.Get("code"))) {
		c.Warn().Printf("Password reset with a wrong two-factor code from %s", c.Remote())
		return c.T().Gettext("Enter the current code from your authenticator app.")
	}
	return ""
}

func (a *API) codeFits(c *gate.Call, secret, code string) bool {
	return code != "" && auth.VerifyTOTP(secret, code, c.Now())
}
