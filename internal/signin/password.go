package signin

import (
	"crypto/sha256"
	"crypto/subtle"
	"path/filepath"

	"golang.org/x/crypto/bcrypt"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const nobodysHash = "$2b$12$abcdefghijklmnopqrstuuwCU5LFOeVtix7Oo2eAZmt5yYzBovV2e"

var compare = bcrypt.CompareHashAndPassword

func PasswordMatches(given, hash, admin string) bool {
	if admin != "" {
		a, b := sha256.Sum256([]byte(given)), sha256.Sum256([]byte(admin))
		return subtle.ConstantTimeCompare(a[:], b[:]) == 1
	}
	if _, err := bcrypt.Cost([]byte(hash)); err != nil || len(given) > auth.MaxPasswordBytes {
		compare([]byte(nobodysHash), nil)
		return false
	}
	return compare([]byte(hash), []byte(given)) == nil
}

func PasswordError(t *i18n.Translations, password string) string {
	switch auth.PasswordProblem(password) {
	case "short":
		return t.Gettext("Password must be at least 8 characters.")
	case "long":
		return t.Gettext("Password must be 72 bytes or fewer, which is the bcrypt limit. " +
			"Accented and non-Latin characters take more than one byte each.")
	}
	return ""
}

func (a *API) signInPage(c *gate.Call, s yamlrt.Map, w Ways, message, next string, hint bool) gate.Reply {
	p := pages.NewSignIn(a.Pages.Common(c, s), message)
	p.Flashes = c.TakeFlashes()
	p.Next = next
	p.LocalAuthEnabled = w.Local
	p.TempPasswordHint = hint
	p.OIDCEnabled = w.OIDC
	p.OIDCDisplayName = w.ProviderName
	return a.Pages.Reply(c, p)
}

func (a *API) login(c *gate.Call, f gate.Form) gate.Reply {
	if !c.AuthRequired() || settings.Truthy(c.Get("authenticated")) {
		return RedirectTo(c, "index")
	}
	s, unreadable := a.Settings.LoadState()
	ways := WaysOn(c, s)
	if unreadable != "" {
		ways.OIDC = false
	}
	next, _ := c.Query("next")
	message := ""
	if posted(c) {
		if refusal := c.CSRFRefusal(); refusal != nil {
			return *refusal
		}
		if !ways.Local {
			return a.signInPage(c, s, ways, c.T().Gettext("Local password login is disabled. Sign in with your identity provider."), next, false)
		}
		if PasswordMatches(f.Get("password"), text(s, "password_hash"), AdminPassword(c)) {
			return a.passwordAccepted(c, f, s, ways)
		}
		message = c.T().Gettext("Incorrect password.")
		c.Warn().Printf("Failed login attempt from %s", c.Remote())
	}
	if ways.GoesToProvider(c) {
		target, _ := pages.URLFor(c.ScriptRoot(), "oidc_login")
		return gate.Redirect(target + "?silent=1")
	}
	return a.signInPage(c, s, ways, message, next, TemporaryPassword(c, s))
}

func (a *API) passwordAccepted(c *gate.Call, f gate.Form, s yamlrt.Map, ways Ways) gate.Reply {
	remember := f.Get("remember") == "on"
	if on(s, "otp_enabled") && AdminPassword(c) == "" {
		if !on(s, "otp_secret") {
			c.Error().Printf("Login refused for the admin from %s - two-factor is enabled but its secret could not be decrypted. "+
				"Restore %s or OTP_ENCRYPTION_KEY, or set ADMIN_PASSWORD to get back in.",
				c.Remote(), filepath.Join(filepath.Dir(a.Settings.Path), auth.OTPKeyFile))
			c.ClearSession()
			return a.signInPage(c, s, ways, c.T().Gettext("Two-factor authentication is switched on for this account, but its "+
				"secret cannot be read, so the code cannot be checked. Signing in with "+
				"only a password is refused. Restore the secret encryption key, or set "+
				"ADMIN_PASSWORD to recover access. See the server log for details."), f.Get("next"), false)
		}
		a.askForCode(c, s, remember, f.Get("next"))
		c.Info().Printf("OTP step required for login from %s", c.Remote())
		return RedirectTo(c, "login_otp")
	}
	if err := a.Start(c, Start{Epoch: Epoch(s), Remember: remember}); err != nil {
		return flaskjson.ServerError(c)
	}
	c.Info().Printf("Successful login from %s", c.Remote())
	if TemporaryPassword(c, s) {
		return changeFirst(c, on(s, "setup_complete"))
	}
	return gate.Redirect(SafeNext(c, f.Get("next")))
}

func changeFirst(c *gate.Call, setupComplete bool) gate.Reply {
	if setupComplete {
		return RedirectTo(c, "force_change_password")
	}
	return RedirectTo(c, "setup")
}

func (a *API) forceChange(c *gate.Call, f gate.Form) gate.Reply {
	s := a.Settings.Load()
	if !on(s, "must_change_password") {
		return RedirectTo(c, "index")
	}
	message := ""
	if posted(c) {
		if refusal := c.CSRFRefusal(); refusal != nil {
			return *refusal
		}
		password := f.Get("new_password")
		message = PasswordError(c.T(), password)
		if message == "" && password != f.Get("confirm_password") {
			message = c.T().Gettext("Passwords do not match.")
		}
		if message == "" {
			return a.changePassword(c, password)
		}
	}
	return a.Pages.Reply(c, pages.NewForceChange(a.Pages.Common(c, s), message))
}

func (a *API) changePassword(c *gate.Call, password string) gate.Reply {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return flaskjson.ServerError(c)
	}
	epoch, err := a.Settings.BumpSessionEpoch(settings.Changes{
		{Key: "password_hash", Value: hash},
		{Key: "must_change_password", Value: false},
		{Key: "setup_password_reset", Value: false},
		{Key: "setup_complete", Value: true},
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	c.Set("epoch", epoch)
	c.Info().Printf("Forced password change completed from %s", c.Remote())
	return RedirectTo(c, "index")
}
