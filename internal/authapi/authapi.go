package authapi

import (
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/confirm"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type Random interface {
	TokenURLSafe(n int) string
	TokenHex(n int) string
	Base32() string
}

type API struct {
	Settings *settings.Store
	Notify   *notify.Store
	Random   Random
	Lookup   func(string) (string, bool)
	Reach    *reach.Client

	once     sync.Once
	failures ratelimit.Failures
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_otp_status":    route{a.otpStatus, nil, nil},
		"api_apikey_status": route{a.apikeyStatus, nil, nil},
		"api_get_oidc":      route{a.getOIDC, nil, nil},

		"api_auth_external_ack": jsonRoute{serve: a.externalAck},
		"api_revoke_sessions":   route{a.revokeSessions, nil, nil},
		"api_otp_setup":         otpSetupRoute{a},
		"api_otp_enable":        jsonRoute{serve: a.otpEnable},
		"api_apikey_revoke":     jsonRoute{serve: a.apikeyRevoke},
		"api_change_password":   jsonRoute{serve: a.changePassword, limits: a.changePasswordLimits},

		"api_otp_disable":     confirmRoute{serve: a.otpDisable, api: a},
		"api_auth_toggle":     confirmRoute{serve: a.authToggle, api: a},
		"api_apikey_generate": confirmRoute{serve: a.apikeyGenerate, extra: a.apikeyLimits, api: a},
		"api_save_oidc":       confirmRoute{serve: a.saveOIDC, api: a},
		"api_test_oidc":       oidcTestRoute{api: a},
	}
}

type route struct {
	serve   func(c *gate.Call) gate.Reply
	prepare func(c *gate.Call) bool
	limits  func(c *gate.Call) []*gate.Limit
}

func (r route) Prepare(c *gate.Call) bool {
	if r.prepare == nil {
		return true
	}
	return r.prepare(c)
}

func (r route) Limits(c *gate.Call) []*gate.Limit {
	if r.limits == nil {
		return nil
	}
	return r.limits(c)
}

func (r route) Serve(c *gate.Call) gate.Reply { return r.serve(c) }

func get(m yamlrt.Map, k string, def any) any {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
}

func str(m yamlrt.Map, k, def string) string {
	return settings.PyStr(get(m, k, def))
}

func caller(c *gate.Call) confirm.Caller {
	cl := confirm.Caller{
		AuthEnabled:   c.AuthEnabled(),
		OIDCActive:    c.OIDCActive(),
		IsKey:         c.IsAPIKey(),
		AdminPassword: settings.PyStrip(c.Getenv("ADMIN_PASSWORD")),
	}
	if !cl.IsKey {
		cl.Session = c.Session()
	}
	return cl
}

func (a *API) otpStatus(c *gate.Call) gate.Reply {
	s := a.Settings.Load()
	enabled := settings.Truthy(get(s, "otp_enabled", false))
	unusable := enabled && !settings.Truthy(get(s, "otp_secret", ""))
	return gate.JSONReply(200, map[string]any{"otp_enabled": enabled, "otp_secret_unreadable": unusable})
}

func (a *API) apikeyStatus(c *gate.Call) gate.Reply {
	s := a.Settings.Load()
	list, _ := get(s, "api_keys", []any{}).([]any)
	keys := make([]any, 0, len(list))
	for _, e := range list {
		k, _ := e.(yamlrt.Map)
		keys = append(keys, map[string]any{
			"id":         jsonValue(get(k, "id", "")),
			"name":       jsonValue(get(k, "name", nil)),
			"preview":    jsonValue(get(k, "preview", nil)),
			"created_at": jsonValue(get(k, "created_at", "")),
		})
	}
	return gate.JSONReply(200, map[string]any{
		"enabled": len(list) > 0,
		"keys":    keys,
		"count":   int64(len(list)),
		"confirm": confirm.Capability(caller(c), confirm.SettingsFrom(s)).JSON(),
	})
}

func (a *API) getOIDC(c *gate.Call) gate.Reply {
	s := a.Settings.Load()
	out := map[string]any{
		"oidc_enabled":                 jsonValue(get(s, "oidc_enabled", false)),
		"oidc_provider_url":            secreturl.MaskCredentials(get(s, "oidc_provider_url", "")),
		"oidc_client_id":               jsonValue(get(s, "oidc_client_id", "")),
		"oidc_client_secret_set":       settings.Truthy(get(s, "oidc_client_secret", "")),
		"oidc_display_name":            jsonValue(get(s, "oidc_display_name", "OIDC")),
		"oidc_allowed_emails":          jsonValue(get(s, "oidc_allowed_emails", "")),
		"oidc_allowed_groups":          jsonValue(get(s, "oidc_allowed_groups", "")),
		"oidc_allow_any_authenticated": settings.Truthy(get(s, "oidc_allow_any_authenticated", false)),
		"oidc_groups_claim":            jsonValue(get(s, "oidc_groups_claim", "groups")),
		"oidc_auto_login":              settings.Truthy(get(s, "oidc_auto_login", false)),
	}
	if settings.Truthy(get(s, "oidc_allow_http", false)) {
		out["oidc_allow_http"] = true
	}
	return gate.JSONReply(200, out)
}

func jsonValue(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		m := make(map[string]any, len(x))
		for _, it := range x {
			m[settings.PyStr(it.Key)] = jsonValue(it.Value)
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = jsonValue(e)
		}
		return out
	}
	return v
}
