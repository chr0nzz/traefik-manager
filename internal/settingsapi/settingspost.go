package settingsapi

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/channels"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var gitSchemes = []string{"https://", "http://", "ssh://", "git://"}

func validGitURL(u string) bool {
	l := pyLower(settings.PyStrip(u))
	for _, s := range gitSchemes {
		if strings.HasPrefix(l, s) {
			return true
		}
	}
	return false
}

func kindKey(v any) string { return pyLower(settings.PyStrip(settings.PyStr(v))) }

type postRoute struct{ a *API }

type postState struct {
	data    yamlrt.Map
	keep    any
	keepSet bool
	log     *i18n.Spec
}

func (r postRoute) Decide(c *gate.Call) bool {
	st := c.State.(postState)
	existing := r.a.Settings.Load()
	path := strOf(st.data, "access_log_path", "")
	if saved, _ := get(existing, "access_log_path", nil).(string); path == "" || path == saved {
		return true
	}
	st.log, _ = r.a.Paths.Problem("log", path, existing)
	c.State = st
	return true
}

func (r postRoute) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	d, isMap := b.Value.(yamlrt.Map)
	if !isMap {
		return c.RefuseObject()
	}
	for _, k := range []string{"acme_json_path", "access_log_path", "static_config_path"} {
		if strings.Contains(settings.PyStr(get(d, k, "")), "\x00") {
			return c.RefuseField(k)
		}
	}
	st := postState{data: d}
	if v, present := d.Get("backup_keep_count"); present && settings.PyStrip(settings.PyStr(v)) != "" {
		n, err := settings.PyIntCall(v)
		if err != nil {
			return c.RefuseWith(bad(c, t(c, "Invalid keep count")))
		}
		st.keep, st.keepSet = settings.PyMaxZero(n), true
	}
	c.State = st
	return true
}

func (r postRoute) Limits(c *gate.Call) []*gate.Limit { return nil }

func (r postRoute) Serve(c *gate.Call) gate.Reply { return r.a.saveSettings(c, c.State.(postState)) }

func (a *API) pathEnv(c *gate.Call) settings.PathEnv {
	backup := "/app/backups"
	if a.Settings.Env != nil {
		if v, set := a.Settings.Env("BACKUP_DIR"); set {
			backup = v
		}
	}
	return settings.PathEnv{SettingsPath: a.Settings.Path, BackupDir: backup, AppDir: a.AppDir, Getenv: c.Getenv}
}

func strOf(d yamlrt.Map, k string, def any) string {
	return settings.PyStrip(settings.PyStr(get(d, k, def)))
}

func bad(c *gate.Call, msg string) gate.Reply {
	return reply(400, map[string]any{"error": msg})
}

func (a *API) saveSettings(c *gate.Call, st postState) gate.Reply {
	d := st.data
	domains := settings.ParseDomains(get(d, "domains", ""))
	if len(domains) == 0 {
		return bad(c, t(c, "At least one domain is required"))
	}
	certResolver := strOf(d, "cert_resolver", "cloudflare")
	apiURL := a.Settings.SafeAPIURL(settings.PyStr(get(d, "traefik_api_url", "http://traefik:8080")))
	if apiURL == "" {
		return bad(c, t(c, "Invalid traefik_api_url - must start with http:// or https://"))
	}
	acme := strOf(d, "acme_json_path", "")
	accessLog := strOf(d, "access_log_path", "")
	static := strOf(d, "static_config_path", "")
	env := a.pathEnv(c)
	for _, p := range []struct{ kind, value, label string }{
		{"static", static, "Static config path: %(problem)s"},
		{"log", accessLog, "Access log path: %(problem)s"},
		{"acme", acme, "acme.json path: %(problem)s"},
	} {
		spec := st.log
		if p.kind != "log" {
			spec = settings.SavedPathProblem(p.kind, p.value, env)
		}
		if spec != nil {
			return bad(c, tf(c, p.label, i18n.Param{Key: "problem", Value: i18n.Render(spec, c.T())}))
		}
	}
	webhookPassword := settings.PyStr(get(d, "webhook_password", ""))
	crowdsecAPIKey := settings.PyStr(get(d, "crowdsec_api_key", ""))
	alertLimit := strOf(d, "crowdsec_alert_limit", "")
	if alertLimit != "" {
		n, err := settings.PyIntCall(alertLimit)
		if err != nil {
			return bad(c, t(c, "Alert limit must be a whole number"))
		}
		if settings.IntCmp(n, 0) < 0 || settings.IntCmp(n, 100000) > 0 {
			return bad(c, t(c, "Alert limit must be between 0 and 100000"))
		}
		alertLimit = settings.PyStr(n)
	}
	machinePassword := settings.PyStr(get(d, "crowdsec_machine_password", ""))
	apiUser := strOf(d, "traefik_api_user", "")
	apiPassword := settings.PyStr(get(d, "traefik_api_password", ""))
	fields := settings.Changes{}
	optional := func(key string, f func(v any) any) {
		if v, ok := d.Get(key); ok {
			fields = append(fields, yamlrt.Item{Key: key, Value: f(v)})
		}
	}
	optional("git_backup_enabled", func(v any) any { return settings.Truthy(v) })
	repoAt, repoSet, gitRepo := 0, false, ""
	if v, ok := d.Get("git_backup_repo"); ok {
		repo := settings.PyStrip(settings.PyStr(v))
		if repo != "" && !validGitURL(repo) {
			return bad(c, t(c, "Invalid git repository URL - must start with https://, http://, ssh:// or git://"))
		}
		repoAt, repoSet, gitRepo = len(fields), true, repo
		fields = append(fields, yamlrt.Item{Key: "git_backup_repo", Value: repo})
	}
	optional("git_backup_branch", func(v any) any {
		if s := settings.PyStrip(settings.PyStr(v)); s != "" {
			return s
		}
		return "main"
	})
	optional("git_backup_username", func(v any) any { return settings.PyStrip(settings.PyStr(v)) })
	gitToken := settings.PyStr(get(d, "git_backup_token", ""))
	optional("git_backup_commit_message", func(v any) any {
		if s := settings.PyStrip(settings.PyStr(v)); s != "" {
			return s
		}
		return "traefik-manager: {action} at {timestamp}"
	})
	optional("git_backup_auto_push", func(v any) any { return settings.Truthy(v) })
	if st.keepSet {
		fields = append(fields, yamlrt.Item{Key: "backup_keep_count", Value: st.keep})
	}
	optional("default_theme", func(v any) any { return pyLower(settings.PyStrip(settings.PyStr(v))) })
	existing := a.Settings.Load()
	if existing == nil {
		return flaskjson.ServerError(c)
	}
	if v, ok := d.Get("notification_channels"); ok {
		if list, isList := v.([]any); isList {
			merged, moved := channels.MergeSecrets(list, get(existing, "notification_channels", []any{}))
			if moved {
				return bad(c, t(c, "Re-enter the channel secrets when changing its URL or type"))
			}
			fields = append(fields, yamlrt.Item{Key: "notification_channels", Value: merged})
		}
	}
	webhookURL, webhookType := strOf(d, "webhook_url", ""), strOf(d, "webhook_type", "discord")
	lapiURL := strOf(d, "crowdsec_lapi_url", "")
	partial := false
	keep := func(incoming string, key string, masked any) string {
		v, isBad := secreturl.Kept(incoming, get(existing, key, ""), masked)
		partial = partial || isBad
		return v
	}
	webhookURL = keep(webhookURL, "webhook_url", secreturl.MaskChannelURL("generic", get(existing, "webhook_url", "")))
	apiURL = keep(apiURL, "traefik_api_url", secreturl.MaskCredentials(get(existing, "traefik_api_url", "")))
	lapiURL = keep(lapiURL, "crowdsec_lapi_url", secreturl.MaskCredentials(get(existing, "crowdsec_lapi_url", "")))
	if repoSet {
		gitRepo = keep(gitRepo, "git_backup_repo", secreturl.MaskCredentials(get(existing, "git_backup_repo", "")))
		fields[repoAt].Value = gitRepo
	}
	if partial {
		return bad(c, t(c, "Type the full URL, or leave the masked one unchanged"))
	}
	webhookMoved := pyLower(webhookType) != kindKey(get(existing, "webhook_type", "")) ||
		!secreturl.Same(webhookURL, get(existing, "webhook_url", ""))
	if webhookPassword == "" && !webhookMoved {
		webhookPassword = settings.PyStr(get(existing, "webhook_password", ""))
	}
	envLAPI := settings.PyStrip(c.Getenv("CROWDSEC_LAPI_URL"))
	newLAPI := lapiURL
	if newLAPI == "" {
		newLAPI = envLAPI
	}
	lapiMoved := newLAPI != "" && !secreturl.Same(newLAPI, crowdsecFrom(existing, c).lapiURL)
	toEnvLAPI := envLAPI != "" && secreturl.Same(newLAPI, envLAPI)
	if lapiMoved && !toEnvLAPI && ((crowdsecAPIKey == "" && settings.PyStrip(c.Getenv("CROWDSEC_API_KEY")) != "") ||
		(machinePassword == "" && settings.PyStrip(c.Getenv("CROWDSEC_MACHINE_PASSWORD")) != "")) {
		return bad(c, t(c, "Re-enter the CrowdSec credentials when changing the LAPI URL"))
	}
	if crowdsecAPIKey == "" && !lapiMoved {
		crowdsecAPIKey = settings.PyStr(get(existing, "crowdsec_api_key", ""))
	}
	if machinePassword == "" && !lapiMoved {
		machinePassword = settings.PyStr(get(existing, "crowdsec_machine_password", ""))
	}
	if apiPassword == "" {
		if settings.Truthy(get(existing, "traefik_api_password", "")) &&
			!secreturl.SameAPIOrigin(apiURL, settings.PyStr(get(existing, "traefik_api_url", ""))) {
			return bad(c, t(c, "Re-enter the Traefik API password when changing the API URL"))
		}
		apiPassword = settings.PyStr(get(existing, "traefik_api_password", ""))
	}
	repoMoved := repoSet && gitRepo != "" &&
		!secreturl.SameGitRemote(gitRepo, secreturl.OrEmpty(get(existing, "git_backup_repo", "")))
	if gitToken == "" && !repoMoved {
		gitToken = settings.PyStr(get(existing, "git_backup_token", ""))
	}
	base := settings.Changes{
		{Key: "domains", Value: domains},
		{Key: "cert_resolver", Value: certResolver},
		{Key: "traefik_api_url", Value: apiURL},
		{Key: "auth_enabled", Value: get(existing, "auth_enabled", true)},
		{Key: "password_hash", Value: get(existing, "password_hash", "")},
		{Key: "visible_tabs", Value: get(existing, "visible_tabs", nil)},
		{Key: "acme_json_path", Value: acme},
		{Key: "access_log_path", Value: accessLog},
		{Key: "static_config_path", Value: static},
		{Key: "webhook_url", Value: webhookURL},
		{Key: "webhook_type", Value: webhookType},
		{Key: "webhook_username", Value: strOf(d, "webhook_username", "")},
		{Key: "webhook_password", Value: webhookPassword},
		{Key: "crowdsec_lapi_url", Value: lapiURL},
		{Key: "crowdsec_api_key", Value: crowdsecAPIKey},
		{Key: "crowdsec_alert_limit", Value: alertLimit},
		{Key: "crowdsec_machine_id", Value: strOf(d, "crowdsec_machine_id", "")},
		{Key: "crowdsec_machine_password", Value: machinePassword},
		{Key: "crowdsec_client_cert", Value: strOf(d, "crowdsec_client_cert", "")},
		{Key: "crowdsec_client_key", Value: strOf(d, "crowdsec_client_key", "")},
		{Key: "crowdsec_ca_cert", Value: strOf(d, "crowdsec_ca_cert", "")},
		{Key: "traefik_api_user", Value: apiUser},
		{Key: "traefik_api_password", Value: apiPassword},
		{Key: "git_backup_token", Value: gitToken},
	}
	if err := a.Settings.Save(append(base, fields...)); err != nil {
		c.Error().Printf("Settings save error")
		return reply(500, map[string]any{"error": err.Error()})
	}
	result := a.Settings.Load()
	if result == nil {
		return flaskjson.ServerError(c)
	}
	out := map[string]any{}
	for _, it := range without(result, hiddenOnSave) {
		out[it.Key] = jsonValue(it.Value)
	}
	out["notification_channels"] = jsonValue(channels.RedactAll(get(result, "notification_channels", nil)))
	maskURLs(out, result)
	return reply(200, map[string]any{"success": true, "settings": out})
}
