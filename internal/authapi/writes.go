package authapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type jsonRoute struct {
	serve  func(c *gate.Call, b flaskjson.Body) gate.Reply
	limits func(c *gate.Call, b flaskjson.Body) []*gate.Limit
}

func (r jsonRoute) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	c.State = b
	return ok
}

func (r jsonRoute) Limits(c *gate.Call) []*gate.Limit {
	if r.limits == nil {
		return nil
	}
	return r.limits(c, c.State.(flaskjson.Body))
}

func (r jsonRoute) Serve(c *gate.Call) gate.Reply { return r.serve(c, c.State.(flaskjson.Body)) }

func ok200(v map[string]any) gate.Reply { return gate.JSONReply(200, v) }

func (a *API) stampSession(c *gate.Call) {
	if settings.Truthy(c.Get("authenticated")) {
		c.Set("epoch", a.sessionEpoch())
	}
}

func (a *API) sessionEpoch() any {
	v := get(a.Settings.Load(), "session_epoch", nil)
	if !settings.Truthy(v) {
		return int64(0)
	}
	switch x := v.(type) {
	case int64:
		return x
	case bool:
		if x {
			return int64(1)
		}
		return int64(0)
	}
	return v
}

func (a *API) externalAck(c *gate.Call, b flaskjson.Body) gate.Reply {
	d := flaskjson.AsDict(flaskjson.Silent(b))
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	ack := settings.Truthy(d.Get("auth_external_ack", nil))
	if ack && c.AuthRequired() {
		return gate.JSONReply(400, map[string]any{"error": c.T().Gettext("Built-in authentication or OIDC is active, so there is nothing to acknowledge")})
	}
	if err := a.Settings.Update(settings.Changes{{Key: "auth_external_ack", Value: ack}}); err != nil {
		return flaskjson.ServerError(c)
	}
	if ack {
		c.Warn().Printf("auth_external_ack set to True by %s - the operator asserts this instance is protected by an external provider", c.Remote())
	} else {
		c.Warn().Printf("auth_external_ack cleared by %s", c.Remote())
	}
	return ok200(map[string]any{"success": true, "auth_external_ack": ack})
}

func (a *API) revokeSessions(c *gate.Call) gate.Reply {
	if _, err := a.Settings.BumpSessionEpoch(nil); err != nil {
		return flaskjson.ServerError(c)
	}
	a.stampSession(c)
	c.Warn().Printf("Every other session was signed out from %s", c.Remote())
	spec := &i18n.Spec{ID: "Every other session was signed out from %(ip)s", Params: []i18n.Param{{Key: "ip", Value: c.Remote()}}}
	a.Notify.Add("warning", notify.Translated(spec), "security", true)
	return ok200(map[string]any{"success": true})
}

const otpIssuer = "traefik-manager"

const (
	pendingSecret   = "otp_pending_secret"
	pendingReplaces = "otp_pending_replaces"
	pendingSince    = "otp_pending_since"
	setupWait       = 600
)

func otpOn(s yamlrt.Map) bool { return settings.Truthy(get(s, "otp_enabled", false)) }

func replaces(s yamlrt.Map) string {
	sum := sha256.Sum256([]byte(pendingReplaces + "\x00" + str(s, "otp_secret", "")))
	return hex.EncodeToString(sum[:])
}

type otpSetupRoute struct{ api *API }

func (r otpSetupRoute) Prepare(c *gate.Call) bool {
	b, _ := confirm.ParseBody(c.Request().Header.Get("Content-Type"), c.Body)
	c.State = b
	return true
}

func (r otpSetupRoute) Limits(c *gate.Call) []*gate.Limit {
	if !otpOn(r.api.Settings.Load()) {
		return nil
	}
	return r.api.confirmLimits(c, c.State.(confirm.Body))
}

func (r otpSetupRoute) Serve(c *gate.Call) gate.Reply {
	return r.api.otpSetup(c, c.State.(confirm.Body))
}

func (a *API) otpSetup(c *gate.Call, b confirm.Body) gate.Reply {
	s := a.Settings.Load()
	if otpOn(s) {
		if r := a.check(c, confirm.ReplaceOTP, b); r != nil {
			return *r
		}
		c.Set(pendingReplaces, replaces(s))
	} else {
		c.Pop(pendingReplaces)
	}
	secret := a.Random.Base32()
	uri := "otpauth://totp/" + otpIssuer + ":Traefik%20Manager?secret=" + secret + "&issuer=" + otpIssuer
	c.Set(pendingSecret, secret)
	c.Set(pendingSince, c.Now().Unix())
	return ok200(map[string]any{"secret": secret, "uri": uri})
}

func forgetSetup(c *gate.Call) {
	c.Pop(pendingSecret)
	c.Pop(pendingReplaces)
	c.Pop(pendingSince)
}

func otpRefused(c *gate.Call, reason, text string) gate.Reply {
	c.Warn().Printf("Two-factor setup from %s refused: %s", c.Remote(), reason)
	return gate.JSONReply(400, map[string]any{"error": text})
}

func (a *API) otpEnable(c *gate.Call, b flaskjson.Body) gate.Reply {
	v, refused := flaskjson.Strict(b)
	if refused != nil {
		return *refused
	}
	d := flaskjson.AsDict(v)
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	raw, isStr := d.Get("code", "").(string)
	if !isStr {
		return flaskjson.WrongType(c, "code")
	}
	code := settings.PyStrip(raw)
	pending, over := c.Get(pendingSecret), c.Get(pendingReplaces)
	if since, timed := c.Session().Number(pendingSince); timed && settings.Truthy(pending) && float64(c.Now().Unix())-since > setupWait {
		forgetSetup(c)
		return otpRefused(c, "the setup is older than 10 minutes", c.T().Gettext("This setup is no longer valid. Start again to get a new QR code."))
	}
	if !settings.Truthy(pending) {
		return otpRefused(c, "no setup is open", c.T().Gettext("This setup is no longer valid. Start again to get a new QR code."))
	}
	secret, isStr := pending.(string)
	if !isStr || !auth.ValidTOTPSecret(secret) {
		return flaskjson.ServerError(c)
	}
	if !auth.VerifyTOTP(secret, code, c.Now()) {
		if auth.TOTPOfAnotherTime(secret, code, c.Now()) {
			return otpRefused(c, "the clocks of the server and the device differ", c.T().Gettext("The clocks of this server and your device differ. Correct the time and enter a new code."))
		}
		return otpRefused(c, "wrong code", c.T().Gettext("Invalid code - please try again."))
	}
	saved, err := a.Settings.Modify(func(now yamlrt.Map) settings.Changes {
		if otpOn(now) && over != replaces(now) {
			return nil
		}
		return settings.Changes{{Key: "otp_secret", Value: secret}, {Key: "otp_enabled", Value: true}}
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	forgetSetup(c)
	if !saved {
		c.Warn().Printf("A new two-factor secret from %s was not saved, two-factor authentication is on and the change was not confirmed", c.Remote())
		return gate.JSONReply(400, map[string]any{"error": c.T().Gettext("This setup is no longer valid. Start again to get a new QR code.")})
	}
	c.Info().Printf("OTP enabled by %s", c.Remote())
	return ok200(map[string]any{"success": true})
}

func keyText(v any) string {
	if !settings.Truthy(v) {
		v = ""
	}
	return settings.PyStrip(settings.PyStr(v))
}

func (a *API) apikeyRevoke(c *gate.Call, b flaskjson.Body) gate.Reply {
	v := flaskjson.Silent(b)
	m, isMap := v.(yamlrt.Map)
	if !isMap {
		m = yamlrt.Map{}
	}
	d := flaskjson.Dict{M: m, OK: true}
	keyID := keyText(d.Get("id", ""))
	preview := keyText(d.Get("preview", ""))
	t := c.T()
	if keyID == "" && preview == "" {
		return gate.JSONReply(400, map[string]any{"ok": false, "error": t.Gettext("id is required")})
	}
	s := a.Settings.Load()
	current, _ := get(s, "api_keys", []any{}).([]any)
	var matched, kept []any
	for _, e := range current {
		k, _ := e.(yamlrt.Map)
		hit := false
		if keyID != "" {
			id, has := k.Get("id")
			hit = has && pyEqualStr(id, keyID)
		} else {
			p, has := k.Get("preview")
			hit = has && pyEqualStr(p, preview)
		}
		if hit {
			matched = append(matched, e)
		} else {
			kept = append(kept, e)
		}
	}
	if keyID != "" && len(matched) == 0 {
		return gate.JSONReply(404, map[string]any{"ok": false, "error": t.Gettext("Key not found")})
	}
	if keyID == "" && len(matched) > 1 {
		return gate.JSONReply(409, map[string]any{"ok": false, "error": t.Gettext("More than one key has this preview, revoke it by id")})
	}
	if kept == nil {
		kept = []any{}
	}
	err := a.Settings.Update(settings.Changes{
		{Key: "otp_secret", Value: get(s, "otp_secret", "")},
		{Key: "otp_enabled", Value: get(s, "otp_enabled", false)},
		{Key: "api_keys", Value: kept},
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	for _, e := range matched {
		k, _ := e.(yamlrt.Map)
		c.Info().Printf("API key %s revoked by %s", settings.PyRepr(get(k, "name", "")), c.Remote())
	}
	return gate.JSONReply(200, map[string]any{"ok": true})
}

func pyEqualStr(v any, s string) bool {
	x, ok := v.(string)
	return ok && x == s
}

func rateLimit(value string, deduct func(gate.Reply) bool) *gate.Limit {
	return &gate.Limit{Limit: ratelimit.Limit{Value: value}, Deduct: deduct}
}

func (a *API) changePasswordLimits(c *gate.Call, b flaskjson.Body) []*gate.Limit {
	l := rateLimit("10 per minute", nil)
	l.Key = c.Remote
	return []*gate.Limit{l}
}

func pyLen(v any) (int, bool) {
	switch x := v.(type) {
	case string:
		return utf8.RuneCountInString(x), true
	case []any:
		return len(x), true
	case yamlrt.Map:
		return len(x), true
	}
	return 0, false
}

func passwordError(t *i18n.Translations, pw any, isNew bool) (string, bool) {
	n, ok := pyLen(pw)
	if !ok {
		return "", false
	}
	if n < 8 {
		if isNew {
			return t.Gettext("New password must be at least 8 characters."), true
		}
		return t.Gettext("Password must be at least 8 characters."), true
	}
	s, isStr := pw.(string)
	if !isStr {
		return "", false
	}
	if len(s) > 72 {
		if isNew {
			return t.Gettext("New password must be 72 bytes or fewer, which is the bcrypt limit. " +
				"Accented and non-Latin characters take more than one byte each."), true
		}
		return t.Gettext("Password must be 72 bytes or fewer, which is the bcrypt limit. " +
			"Accented and non-Latin characters take more than one byte each."), true
	}
	return "", true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func (a *API) changePassword(c *gate.Call, b flaskjson.Body) gate.Reply {
	v, refused := flaskjson.Strict(b)
	if refused != nil {
		return *refused
	}
	d := flaskjson.AsDict(v)
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	current := d.Get("current_password", "")
	newPW := d.Get("new_password", "")
	confirmPW := d.Get("confirm_password", "")
	t := c.T()
	msg, ok := passwordError(t, newPW, true)
	if !ok {
		return flaskjson.WrongType(c, "new_password")
	}
	if msg != "" {
		return gate.JSONReply(400, map[string]any{"error": msg})
	}
	pw := newPW.(string)
	if cs, isStr := confirmPW.(string); !isStr || cs != pw {
		return gate.JSONReply(400, map[string]any{"error": t.Gettext("Passwords do not match.")})
	}
	s := a.Settings.Load()
	hash, _ := get(s, "password_hash", "").(string)
	admin := settings.PyStrip(c.Getenv("ADMIN_PASSWORD"))
	var good bool
	if admin != "" {
		cur, _ := current.(string)
		good = subtle.ConstantTimeCompare([]byte(cur), []byte(admin)) == 1
	} else {
		cur, isStr := current.(string)
		good = hash != "" && isStr && auth.CheckPassword(cur, hash)
	}
	if !good {
		c.Warn().Printf("Failed password change attempt from %s", c.Remote())
		return gate.JSONReply(403, map[string]any{"error": t.Gettext("Current password is incorrect.")})
	}
	newHash, err := auth.HashPassword(pw)
	if err != nil {
		return flaskjson.ServerError(c)
	}
	_, err = a.Settings.BumpSessionEpoch(settings.Changes{
		{Key: "password_hash", Value: newHash},
		{Key: "must_change_password", Value: false},
		{Key: "setup_password_reset", Value: false},
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	if settings.Truthy(c.Get("authenticated")) {
		c.Set("epoch", a.sessionEpoch())
	}
	c.Info().Printf("Password changed successfully from %s", c.Remote())
	return ok200(map[string]any{"success": true})
}
