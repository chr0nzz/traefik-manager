package settingsapi

import (
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/channels"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var hiddenOnRead = []string{
	"password_hash", "oidc_client_secret", "webhook_password", "crowdsec_api_key", "crowdsec_machine_password",
	"traefik_api_password", "otp_secret", "agents", "api_keys", "api_key_hash", "admin_password_fp",
}

var hiddenOnSave = []string{
	"password_hash", "oidc_client_secret", "crowdsec_api_key", "crowdsec_machine_password", "traefik_api_password",
	"git_backup_token", "webhook_password", "otp_secret", "agents", "api_keys", "api_key_hash", "admin_password_fp",
}

var credentialURLFields = []string{"traefik_api_url", "git_backup_repo", "crowdsec_lapi_url", "oidc_provider_url"}

func maskURLs(out map[string]any, s yamlrt.Map) {
	out["webhook_url"] = jsonValue(secreturl.MaskChannelURL("generic", get(s, "webhook_url", "")))
	for _, k := range credentialURLFields {
		out[k] = secreturl.MaskCredentials(get(s, k, ""))
	}
}

func inList(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func without(m yamlrt.Map, keys []string) yamlrt.Map {
	out := make(yamlrt.Map, 0, len(m))
	for _, it := range m {
		if !inList(keys, it.Key) {
			out = append(out, it)
		}
	}
	return out
}

func strippedSetting(s yamlrt.Map, key string, c *gate.Call, env string) string {
	if v := settings.PyStrip(settings.PyStr(get(s, key, ""))); v != "" {
		return v
	}
	return settings.PyStrip(c.Getenv(env))
}

type crowdsecState struct {
	lapiURL, apiKey, machineID, machinePassword, clientCert, clientKey string
}

func crowdsecFrom(s yamlrt.Map, c *gate.Call) crowdsecState {
	return crowdsecState{
		lapiURL:         strippedSetting(s, "crowdsec_lapi_url", c, "CROWDSEC_LAPI_URL"),
		apiKey:          strippedSetting(s, "crowdsec_api_key", c, "CROWDSEC_API_KEY"),
		machineID:       strippedSetting(s, "crowdsec_machine_id", c, "CROWDSEC_MACHINE_ID"),
		machinePassword: strippedSetting(s, "crowdsec_machine_password", c, "CROWDSEC_MACHINE_PASSWORD"),
		clientCert:      strippedSetting(s, "crowdsec_client_cert", c, "CROWDSEC_CLIENT_CERT"),
		clientKey:       strippedSetting(s, "crowdsec_client_key", c, "CROWDSEC_CLIENT_KEY"),
	}
}

func (cs crowdsecState) hasMachine() bool {
	return (cs.machineID != "" && cs.machinePassword != "") || (cs.clientCert != "" && cs.clientKey != "")
}

func hasPassword(adminPassword string, unreadable bool, s yamlrt.Map) bool {
	return settings.PyStrip(adminPassword) != "" || unreadable || settings.Truthy(get(s, "password_hash", ""))
}

func (a *API) readView(c *gate.Call) (gate.Reply, bool) {
	s := a.Settings.Load()
	if s == nil {
		return gate.Reply{}, false
	}
	unreadable := a.Settings.Unreadable() != ""
	cs := crowdsecFrom(s, c)
	out := map[string]any{}
	for _, it := range without(s, hiddenOnRead) {
		out[it.Key] = jsonValue(it.Value)
	}
	authEnv := pyLower(settings.PyStrip(c.Getenv("AUTH_ENABLED")))
	out["traefik_api_password_set"] = settings.Truthy(get(s, "traefik_api_password", ""))
	out["auth_enabled"] = c.AuthEnabled()
	out["oidc_active"] = c.OIDCActive()
	out["no_auth"] = !c.AuthRequired()
	out["auth_external_ack"] = settings.Truthy(get(s, "auth_external_ack", nil))
	out["has_password"] = hasPassword(c.Getenv("ADMIN_PASSWORD"), unreadable, s)
	out["auth_env_forced"] = authEnv == "false" || authEnv == "0" || authEnv == "no"
	out["oidc_client_secret_set"] = settings.Truthy(get(s, "oidc_client_secret", ""))
	out["crowdsec_api_key_set"] = cs.apiKey != ""
	out["crowdsec_machine_password_set"] = cs.machinePassword != ""
	out["crowdsec_enabled"] = cs.lapiURL != "" && (cs.apiKey != "" || cs.hasMachine())
	out["git_backup_token_set"] = settings.Truthy(get(s, "git_backup_token", ""))
	delete(out, "git_backup_token")
	out["notification_channels"] = jsonValue(channels.RedactAll(get(s, "notification_channels", nil)))
	maskURLs(out, s)
	langs := []any{}
	for _, l := range a.Settings.Catalogs.LanguageOptions() {
		langs = append(langs, map[string]any{"tag": l.Tag, "name": l.Name, "code": l.Code, "region": l.Region})
	}
	out["available_languages"] = langs
	body, err := auth.PyJSON(out)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: 200, Ctype: "application/json", Body: append(body, '\n')}, true
}

type getRoute struct{ a *API }

func (r getRoute) Prepare(c *gate.Call) bool {
	rep, ok := r.a.readView(c)
	if !ok {
		return false
	}
	c.State = rep
	return true
}

func (r getRoute) Limits(c *gate.Call) []*gate.Limit { return nil }

func (r getRoute) Serve(c *gate.Call) gate.Reply { return c.State.(gate.Reply) }
