package authapi

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type confirmState struct {
	json flaskjson.Body
	conf confirm.Body
}

type confirmRoute struct {
	serve func(c *gate.Call, st confirmState) gate.Reply
	extra func(c *gate.Call) []*gate.Limit
	api   *API
}

func (r confirmRoute) Prepare(c *gate.Call) bool {
	c.State = confirmState{}
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	cb, ok := confirm.ParseBody(c.Request().Header.Get("Content-Type"), c.Body)
	if !ok {
		return false
	}
	c.State = confirmState{json: b, conf: cb}
	return true
}

func (r confirmRoute) Limits(c *gate.Call) []*gate.Limit {
	st := c.State.(confirmState)
	var out []*gate.Limit
	if r.extra != nil {
		out = append(out, r.extra(c)...)
	}
	return append(out, r.api.confirmLimits(c, st.conf)...)
}

func (r confirmRoute) Serve(c *gate.Call) gate.Reply { return r.serve(c, c.State.(confirmState)) }

func (a *API) limitsFor() *ratelimit.Failures {
	a.once.Do(func() { a.failures.Lookup = a.Lookup })
	return &a.failures
}

func (a *API) confirmLimits(c *gate.Call, b confirm.Body) []*gate.Limit {
	f := a.limitsFor()
	breach := func(c *gate.Call) gate.Reply {
		ans := confirm.RateLimited(c.T())
		return gate.Reply{Status: ans.Status, Ctype: "application/json", Body: ans.Body}
	}
	unsent := func() bool { return !b.Sent() }
	attempt := &gate.Limit{
		Limit: ratelimit.Limit{Value: confirm.AttemptLimit, Scope: confirm.AttemptScope, Shared: true,
			Key: c.Remote, Exempt: unsent},
		Deduct:   func(r gate.Reply) bool { return r.Failure != "" },
		OnBreach: breach,
	}
	password := &gate.Limit{
		Limit:    f.Login(unsent),
		Deduct:   func(r gate.Reply) bool { return r.Failure == "password" },
		OnBreach: breach,
	}
	otp := &gate.Limit{
		Limit:    f.OTP(unsent),
		Deduct:   func(r gate.Reply) bool { return r.Failure == "otp" },
		OnBreach: breach,
	}
	return []*gate.Limit{attempt, password, otp}
}

func (a *API) check(c *gate.Call, action string, b confirm.Body) *gate.Reply {
	ans, err := confirm.Check(confirm.Request{
		Action:     action,
		Caller:     caller(c),
		Settings:   confirm.SettingsFrom(a.Settings.Load()),
		Body:       b,
		RemoteAddr: c.Remote(),
		Now:        c.Now(),
		Location:   time.Local,
		T:          c.T(),
		Logs:       confirm.Logs{Info: c.Info(), Warn: c.Warn(), Error: c.Error()},
	})
	if err != nil {
		r := flaskjson.ServerError(c)
		return &r
	}
	if ans == nil {
		return nil
	}
	return &gate.Reply{Status: ans.Status, Ctype: "application/json", Body: ans.Body, Failure: ans.Failure}
}

func (a *API) authRequiredNow(c *gate.Call) bool {
	s := a.Settings.Load()
	switch strings.ToLower(strings.TrimSpace(c.Getenv("AUTH_ENABLED"))) {
	case "false", "0", "no":
		return settings.Truthy(get(s, "oidc_enabled", false))
	case "true", "1", "yes":
		return true
	}
	return settings.Truthy(get(s, "auth_enabled", true)) || settings.Truthy(get(s, "oidc_enabled", false))
}

func (a *API) otpDisable(c *gate.Call, st confirmState) gate.Reply {
	if r := a.check(c, "otp_disable", st.conf); r != nil {
		return *r
	}
	if _, err := a.Settings.BumpSessionEpoch(settings.Changes{{Key: "otp_secret", Value: ""}, {Key: "otp_enabled", Value: false}}); err != nil {
		return flaskjson.ServerError(c)
	}
	a.stampSession(c)
	c.Info().Printf("OTP disabled by %s", c.Remote())
	return ok200(map[string]any{"success": true})
}

func (a *API) authToggle(c *gate.Call, st confirmState) gate.Reply {
	v, refused := flaskjson.Strict(st.json)
	if refused != nil {
		return *refused
	}
	d := flaskjson.AsDict(v)
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	enabled := settings.Truthy(d.Get("auth_enabled", true))
	if !enabled {
		if r := a.check(c, "auth_disable", st.conf); r != nil {
			return *r
		}
	}
	if err := a.Settings.Update(settings.Changes{{Key: "auth_enabled", Value: enabled}}); err != nil {
		return flaskjson.ServerError(c)
	}
	word := "False"
	if enabled {
		word = "True"
	}
	c.Info().Printf("auth_enabled set to %s by %s", word, c.Remote())
	reauth := a.authRequiredNow(c) && !settings.Truthy(c.Get("authenticated"))
	return ok200(map[string]any{"success": true, "auth_enabled": enabled, "reauth_required": reauth})
}

func runes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func (a *API) apikeyLimits(c *gate.Call) []*gate.Limit {
	l := rateLimit("5 per hour", func(r gate.Reply) bool { return r.Status == 200 })
	l.Key = c.Remote
	return []*gate.Limit{l}
}

func (a *API) apikeyGenerate(c *gate.Call, st confirmState) gate.Reply {
	d := flaskjson.AsDict(flaskjson.Silent(st.json))
	if !d.OK {
		return flaskjson.NotObject(c)
	}
	name := runes(settings.PyStrip(settings.PyStr(d.Get("device_name", ""))), 50)
	t := c.T()
	if name == "" {
		return gate.JSONReply(400, map[string]any{"ok": false, "error": t.Gettext("device_name is required")})
	}
	if r := a.check(c, "apikey_create", st.conf); r != nil {
		return *r
	}
	s := a.Settings.Load()
	keys, _ := get(s, "api_keys", []any{}).([]any)
	if len(keys) >= 10 {
		return gate.JSONReply(400, map[string]any{"ok": false, "error": t.Gettext("Maximum of 10 API keys reached")})
	}
	key := a.Random.TokenURLSafe(32)
	preview := runes(key, 8) + "..." + string([]rune(key)[max(0, len([]rune(key))-4):])
	taken := map[string]bool{}
	for _, e := range keys {
		k, _ := e.(yamlrt.Map)
		if id, ok := k.Get("id"); ok {
			taken[settings.PyStr(id)] = true
		}
	}
	id := settings.APIKeyID(yamlrt.Map{{Key: "hash", Value: a.Random.TokenHex(16)}}, taken)
	sum := sha256.Sum256([]byte(key))
	entry := yamlrt.Map{
		{Key: "id", Value: id},
		{Key: "name", Value: name},
		{Key: "hash", Value: "sha256:" + hex.EncodeToString(sum[:])},
		{Key: "preview", Value: preview},
		{Key: "created_at", Value: c.Now().UTC().Format("2006-01-02 15:04")},
	}
	next := append(append([]any{}, keys...), entry)
	err := a.Settings.Update(settings.Changes{
		{Key: "otp_secret", Value: get(s, "otp_secret", "")},
		{Key: "otp_enabled", Value: get(s, "otp_enabled", false)},
		{Key: "api_keys", Value: next},
	})
	if err != nil {
		return flaskjson.ServerError(c)
	}
	c.Info().Printf("API key '%s' generated by %s", name, c.Remote())
	return ok200(map[string]any{"ok": true, "key": key})
}

func pyStrOr(d flaskjson.Dict, k string, def any) string {
	return settings.PyStrip(settings.PyStr(d.Get(k, def)))
}

func signInChanges(s yamlrt.Map, d flaskjson.Dict) bool {
	wasOn := settings.Truthy(get(s, "oidc_enabled", nil))
	nowOn := settings.Truthy(d.Get("oidc_enabled", false))
	if wasOn != nowOn {
		return true
	}
	if !nowOn {
		return false
	}
	secret := pyStrOr(d, "oidc_client_secret", "")
	if secret != "" && !equalAny(get(s, "oidc_client_secret", ""), secret) {
		return true
	}
	fields := [][2]string{{"oidc_provider_url", ""}, {"oidc_client_id", ""}, {"oidc_allowed_emails", ""},
		{"oidc_allowed_groups", ""}, {"oidc_groups_claim", "groups"}}
	for _, f := range fields {
		stored := get(s, f[0], f[1])
		if !settings.Truthy(stored) {
			stored = f[1]
		}
		if pyStrOr(d, f[0], f[1]) != settings.PyStrip(settings.PyStr(stored)) {
			return true
		}
	}
	if allowsHTTP(s, d) != settings.Truthy(get(s, "oidc_allow_http", false)) {
		return true
	}
	return settings.Truthy(d.Get("oidc_allow_any_authenticated", false)) != settings.Truthy(get(s, "oidc_allow_any_authenticated", false))
}

func allowsHTTP(s yamlrt.Map, d flaskjson.Dict) bool {
	return settings.Truthy(d.Get("oidc_allow_http", get(s, "oidc_allow_http", false)))
}

func equalAny(v any, s string) bool {
	x, ok := v.(string)
	return ok && x == s
}

func (a *API) saveOIDC(c *gate.Call, st confirmState) gate.Reply {
	v := flaskjson.Silent(st.json)
	m, isMap := v.(yamlrt.Map)
	if !isMap {
		m = yamlrt.Map{}
	}
	d := flaskjson.Dict{M: m, OK: true}
	fail := func() gate.Reply {
		c.Error().Printf("OIDC save error")
		return gate.JSONReply(500, map[string]any{"ok": false, "error": c.T().Gettext("Save failed")})
	}
	s := a.Settings.Load()
	providerURL, badURL := secreturl.Kept(secreturl.OrEmpty(d.Get("oidc_provider_url", "")), get(s, "oidc_provider_url", ""),
		secreturl.MaskCredentials(get(s, "oidc_provider_url", "")))
	if badURL {
		return gate.JSONReply(400, map[string]any{"ok": false,
			"error": c.T().Gettext("Type the full URL, or leave the masked one unchanged")})
	}
	m = withItem(m, "oidc_provider_url", providerURL)
	d = flaskjson.Dict{M: m, OK: true}
	if signInChanges(s, d) {
		if r := a.check(c, "oidc_change", st.conf); r != nil {
			return *r
		}
	}
	secret := pyStrOr(d, "oidc_client_secret", "")
	var secretValue any = secret
	if secret == "" {
		if secreturl.SecretMoved(false, get(s, "oidc_client_secret", nil), providerURL, get(s, "oidc_provider_url", "")) {
			return gate.JSONReply(400, map[string]any{"ok": false,
				"error": c.T().Gettext("Re-enter the client secret when changing the provider URL")})
		}
		secretValue = get(s, "oidc_client_secret", "")
	}
	orText := func(k, def string) string {
		if v := pyStrOr(d, k, def); v != "" {
			return v
		}
		return def
	}
	changes := settings.Changes{
		{Key: "oidc_enabled", Value: settings.Truthy(d.Get("oidc_enabled", false))},
		{Key: "oidc_provider_url", Value: pyStrOr(d, "oidc_provider_url", "")},
		{Key: "oidc_client_id", Value: pyStrOr(d, "oidc_client_id", "")},
		{Key: "oidc_client_secret", Value: secretValue},
		{Key: "oidc_display_name", Value: orText("oidc_display_name", "OIDC")},
		{Key: "oidc_allowed_emails", Value: pyStrOr(d, "oidc_allowed_emails", "")},
		{Key: "oidc_allowed_groups", Value: pyStrOr(d, "oidc_allowed_groups", "")},
		{Key: "oidc_allow_any_authenticated", Value: settings.Truthy(d.Get("oidc_allow_any_authenticated", false))},
		{Key: "oidc_groups_claim", Value: orText("oidc_groups_claim", "groups")},
		{Key: "oidc_auto_login", Value: settings.Truthy(d.Get("oidc_auto_login", false))},
	}
	if allow := allowsHTTP(s, d); allow != settings.Truthy(get(s, "oidc_allow_http", false)) {
		changes = append(changes, yamlrt.Item{Key: "oidc_allow_http", Value: allow})
	}
	if err := a.Settings.Update(changes); err != nil {
		return fail()
	}
	reauth := a.authRequiredNow(c) && !settings.Truthy(c.Get("authenticated"))
	return ok200(map[string]any{"ok": true, "reauth_required": reauth})
}

func withItem(m yamlrt.Map, k string, v any) yamlrt.Map {
	out := append(yamlrt.Map(nil), m...)
	for i := range out {
		if out[i].Key == k {
			out[i].Value = v
			return out
		}
	}
	return append(out, yamlrt.Item{Key: k, Value: v})
}
