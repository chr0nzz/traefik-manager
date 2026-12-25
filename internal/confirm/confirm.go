package confirm

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	APIKeysMustConfirm = true
	Version            = 1
	RecentSeconds      = 300
	MaxFieldLength     = 1024
	AttemptLimit       = "5 per minute"
	AttemptScope       = "confirm-failures"
	SignedInAgain      = "oidc_reauth"
	SignInAgainStarted = "oidc_reauth_started"
)

var Fields = []string{"confirm_password", "confirm_otp"}

var Actions = []string{
	"otp_disable",
	"auth_disable",
	"apikey_create",
	"agent_create",
	"agent_delete",
	"agent_rotate_key",
	"agent_key_create",
	"oidc_change",
}

const ReplaceOTP = "otp_replace"

var Codes = []string{
	"confirm_required",
	"confirm_otp_required",
	"confirm_invalid",
	"confirm_unavailable",
	"confirm_rate_limited",
}

var ErrUnknownAction = errors.New("unknown confirmation action")

type Translator interface {
	Gettext(msgid string) string
}

type Body struct {
	Password string
	Code     string
}

func (b Body) Sent() bool {
	return b.Password != "" || b.Code != ""
}

func isJSON(contentType string) bool {
	mt, _, _ := strings.Cut(contentType, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	return mt == "application/json" || (strings.HasPrefix(mt, "application/") && strings.HasSuffix(mt, "+json"))
}

func ParseBody(contentType string, body []byte) (Body, bool) {
	if !isJSON(contentType) {
		return Body{}, true
	}
	v, err := pyjson.Loads(body)
	if err != nil {
		return Body{}, errors.Is(err, jsonin.ErrNotJSON)
	}
	m, _ := v.(yamlrt.Map)
	return Body{Password: field(m, "confirm_password"), Code: field(m, "confirm_otp")}, true
}

func field(m yamlrt.Map, name string) string {
	v, _ := m.Get(name)
	s, ok := v.(string)
	if !ok {
		return ""
	}
	r := []rune(s)
	if len(r) > MaxFieldLength {
		return string(r[:MaxFieldLength])
	}
	return s
}

func StripFields(data any) any {
	m, ok := data.(map[string]any)
	if !ok {
		return data
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if k == "confirm_password" || k == "confirm_otp" {
			continue
		}
		out[k] = v
	}
	return out
}

type Settings struct {
	PasswordHash string
	OTPEnabled   bool
	OTPSecret    string
}

func SettingsFrom(m yamlrt.Map) Settings {
	get := func(k string) any {
		v, _ := m.Get(k)
		return v
	}
	hash, _ := get("password_hash").(string)
	secret, _ := get("otp_secret").(string)
	return Settings{PasswordHash: hash, OTPEnabled: settings.Truthy(get("otp_enabled")), OTPSecret: secret}
}

type Caller struct {
	AuthEnabled   bool
	OIDCActive    bool
	IsKey         bool
	Session       auth.Session
	AdminPassword string
}

func (c Caller) authRequired() bool { return c.AuthEnabled || c.OIDCActive }

type Info struct {
	Required     bool
	Password     bool
	OTP          bool
	RecentSignIn bool
}

func (i Info) JSON() map[string]any {
	actions := make([]any, len(Actions))
	for n, a := range Actions {
		actions[n] = a
	}
	return map[string]any{
		"version":        int64(Version),
		"required":       i.Required,
		"password":       i.Password,
		"otp":            i.OTP,
		"recent_sign_in": i.RecentSignIn,
		"recent_seconds": int64(RecentSeconds),
		"actions":        actions,
	}
}

func passwordAvailable(c Caller, s Settings) bool {
	return c.AuthEnabled && (c.AdminPassword != "" || s.PasswordHash != "")
}

func otpNeeded(c Caller, s Settings) bool {
	return s.OTPEnabled && c.AdminPassword == ""
}

func oidcSession(c Caller) bool {
	if c.IsKey || !c.OIDCActive {
		return false
	}
	v, ok := c.Session["auth_method"].(string)
	return ok && v == "oidc"
}

func Capability(c Caller, s Settings) Info {
	var info Info
	if !c.authRequired() {
		return info
	}
	password := passwordAvailable(c, s)
	info.Required = true
	if c.IsKey {
		info.Required = APIKeysMustConfirm
	}
	info.Password = password
	info.OTP = password && otpNeeded(c, s)
	info.RecentSignIn = oidcSession(c)
	return info
}

func signedInRecently(sess auth.Session, now time.Time, loc *time.Location) bool {
	if again, _ := sess[SignedInAgain].(bool); !again || truthy(sess["oidc_silent"]) {
		return false
	}
	raw, ok := sess["login_time"].(string)
	if !ok || raw == "" {
		return false
	}
	started, ok := FromISOFormat(raw, loc)
	if !ok {
		return false
	}
	age := float64(now.UnixNano())/1e9 - started.Seconds()
	return age >= 0 && age <= RecentSeconds
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return true
}

func message(code string, info Info, t Translator) string {
	switch code {
	case "confirm_required":
		if info.RecentSignIn && !info.Password {
			return t.Gettext("Sign in again to confirm this action.")
		}
		if info.OTP {
			return t.Gettext("Enter your password and two-factor code to confirm this action.")
		}
		return t.Gettext("Enter your password to confirm this action.")
	case "confirm_otp_required":
		return t.Gettext("Enter your two-factor code to confirm this action.")
	case "confirm_invalid":
		return t.Gettext("The password or two-factor code is incorrect.")
	case "confirm_secret_unreadable":
		return t.Gettext("Two-factor authentication is on, but its secret cannot be read, so this action " +
			"cannot be confirmed. Restore the secret encryption key, or set ADMIN_PASSWORD.")
	}
	return t.Gettext("This action cannot be confirmed with an API key on this server. Use the web interface.")
}

type Answer struct {
	Status  int
	Body    []byte
	Failure string
}

func jsonAnswer(status int, v map[string]any) *Answer {
	b, err := auth.PyJSON(v)
	if err != nil {
		panic(err)
	}
	return &Answer{Status: status, Body: append(b, '\n')}
}

func Refusal(code string, info Info, t Translator, messageCode string) *Answer {
	if messageCode == "" {
		messageCode = code
	}
	return jsonAnswer(403, map[string]any{
		"ok":      false,
		"code":    code,
		"error":   message(messageCode, info, t),
		"confirm": info.JSON(),
	})
}

func RateLimited(t Translator) *Answer {
	return jsonAnswer(429, map[string]any{
		"ok":    false,
		"code":  "confirm_rate_limited",
		"error": t.Gettext("Too many failed confirmations. Try again later."),
	})
}

type Logs struct {
	Info, Warn, Error *log.Logger
}

func (l Logs) put(lg *log.Logger, format string, args ...any) {
	if lg != nil {
		lg.Printf(format, args...)
	}
}

type Request struct {
	Action     string
	Caller     Caller
	Settings   Settings
	Body       Body
	RemoteAddr string
	Now        time.Time
	Location   *time.Location
	T          Translator
	Logs       Logs
}

func passwordOK(given string, c Caller, s Settings) bool {
	if c.AdminPassword != "" {
		return subtle.ConstantTimeCompare([]byte(given), []byte(c.AdminPassword)) == 1
	}
	return s.PasswordHash != "" && auth.CheckPassword(given, s.PasswordHash)
}

func Check(r Request) (*Answer, error) {
	known := r.Action == ReplaceOTP
	for _, a := range Actions {
		if a == r.Action {
			known = true
		}
	}
	if !known {
		return nil, ErrUnknownAction
	}
	c := r.Caller
	if !c.authRequired() {
		return nil, nil
	}
	info := Capability(c, r.Settings)
	password, code := r.Body.Password, r.Body.Code
	who := "session"
	if c.IsKey {
		who = "API key"
	}
	action, addr, lg := r.Action, r.RemoteAddr, r.Logs
	loc := r.Location
	if loc == nil {
		loc = time.Local
	}

	if password == "" && code == "" {
		if info.RecentSignIn && signedInRecently(c.Session, r.Now, loc) {
			lg.put(lg.Info, "%s confirmed by a recent sign-in from %s", action, addr)
			return nil, nil
		}
		if !info.Required {
			lg.put(lg.Warn, "%s by API key without confirmation from %s", action, addr)
			return nil, nil
		}
		if !info.Password && !info.RecentSignIn {
			lg.put(lg.Warn, "%s refused for %s from %s, no confirmation method", action, who, addr)
			return Refusal("confirm_unavailable", info, r.T, ""), nil
		}
		return Refusal("confirm_required", info, r.T, ""), nil
	}

	if !info.Password {
		lg.put(lg.Warn, "%s refused for %s from %s, password confirmation is not available", action, who, addr)
		return Refusal("confirm_unavailable", info, r.T, ""), nil
	}
	if info.OTP && r.Settings.OTPSecret == "" {
		lg.put(lg.Error, "%s refused for %s from %s, two-factor secret cannot be read", action, who, addr)
		return Refusal("confirm_unavailable", info, r.T, "confirm_secret_unreadable"), nil
	}
	if info.OTP && settings.PyStrip(code) == "" {
		return Refusal("confirm_otp_required", info, r.T, ""), nil
	}
	if !passwordOK(password, c, r.Settings) {
		lg.put(lg.Warn, "%s refused for %s from %s, wrong confirmation password", action, who, addr)
		a := Refusal("confirm_invalid", info, r.T, "")
		a.Failure = "password"
		return a, nil
	}
	if info.OTP && !otpOK(code, r.Settings.OTPSecret, r.Now, lg) {
		lg.put(lg.Warn, "%s refused for %s from %s, wrong confirmation code", action, who, addr)
		a := Refusal("confirm_invalid", info, r.T, "")
		a.Failure = "otp"
		return a, nil
	}
	lg.put(lg.Info, "%s confirmed with the password by %s from %s", action, who, addr)
	return nil, nil
}

func otpOK(code, secret string, now time.Time, lg Logs) bool {
	if !auth.ValidTOTPSecret(secret) {
		lg.put(lg.Error, "OTP verify error during confirmation - secret may be corrupt")
		return false
	}
	return auth.VerifyTOTP(secret, settings.PyStrip(code), now)
}
