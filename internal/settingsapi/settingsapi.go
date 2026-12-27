package settingsapi

import (
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type API struct {
	Settings *settings.Store
	AppDir   string
	Reach    *reach.Client
	Paths    *settings.Paths
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_save_theme":               route{serve: a.saveTheme},
		"api_save_language":            route{serve: a.saveLanguage},
		"api_ui_prefs":                 route{serve: a.uiPrefs},
		"api_save_log_lines":           route{serve: a.saveLogLines},
		"api_save_route_health":        route{serve: a.saveRouteHealth},
		"api_save_backup_retention":    route{serve: a.saveBackupRetention},
		"api_save_tabs":                route{serve: a.saveTabs},
		"api_get_settings":             getRoute{a: a},
		"api_save_settings":            postRoute{a: a},
		"api_webhook_test":             outRoute{prepare: a.prepareWebhookTest, serve: a.serveWebhookTest},
		"api_settings_test_connection": outRoute{prepare: a.prepareTestConnection, serve: a.serveTestConnection},
	}
}

type route struct {
	serve func(c *gate.Call, b flaskjson.Body) gate.Reply
}

func (r route) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	c.State = b
	return true
}

func (r route) Limits(c *gate.Call) []*gate.Limit { return nil }

func (r route) Serve(c *gate.Call) gate.Reply { return r.serve(c, c.State.(flaskjson.Body)) }

func reply(status int, v map[string]any) gate.Reply { return gate.JSONReply(status, v) }

func t(c *gate.Call, msgid string) string { return c.T().Gettext(msgid) }

func tf(c *gate.Call, msgid string, params ...i18n.Param) string {
	return i18n.Render(&i18n.Spec{ID: msgid, Params: params}, c.T())
}

func get(m yamlrt.Map, k string, def any) any {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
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

func pyLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i̇"))
}

func silentDict(b flaskjson.Body) (yamlrt.Map, bool) {
	v := flaskjson.Silent(b)
	if !settings.Truthy(v) {
		return yamlrt.Map{}, true
	}
	m, ok := v.(yamlrt.Map)
	return m, ok
}

func saveFailed(c *gate.Call, what string) gate.Reply {
	c.Error().Printf("%s", what)
	return reply(500, map[string]any{"success": false, "error": t(c, "Save failed")})
}

func (a *API) saveTheme(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, ok := silentDict(b)
	if !ok {
		return flaskjson.NotObject(c)
	}
	theme := pyLower(settings.PyStrip(settings.PyStr(get(d, "default_theme", ""))))
	if theme != "dark" && theme != "light" && theme != "system" {
		return reply(400, map[string]any{"success": false, "error": t(c, "Invalid theme")})
	}
	if err := a.Settings.Update(settings.Changes{{Key: "default_theme", Value: theme}}); err != nil {
		return saveFailed(c, "Theme save error")
	}
	return reply(200, map[string]any{"success": true, "default_theme": theme})
}

func (a *API) saveLanguage(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, ok := silentDict(b)
	if !ok {
		return flaskjson.NotObject(c)
	}
	raw := settings.PyStrip(settings.PyStr(get(d, "default_language", "")))
	tag := a.Settings.Catalogs.Normalize(raw)
	if raw != "" && tag == "" {
		return reply(400, map[string]any{"success": false, "error": t(c, "Unknown language")})
	}
	if err := a.Settings.Update(settings.Changes{{Key: "default_language", Value: tag}}); err != nil {
		return saveFailed(c, "Language save error")
	}
	return reply(200, map[string]any{"success": true, "default_language": tag})
}

func (a *API) uiPrefs(c *gate.Call, b flaskjson.Body) gate.Reply {
	existing := a.Settings.Load()
	if c.Request().Method == "GET" || c.Request().Method == "HEAD" {
		accent := settings.AccentOf(get(existing, "ui_prefs", nil))
		steps, _ := settings.ParseLogLineSteps(get(existing, "log_line_steps", nil))
		if len(steps) == 0 {
			steps = settings.DefaultLogLineSteps()
		}
		return reply(200, map[string]any{"ok": true, "ui_prefs": jsonValue(get(existing, "ui_prefs", yamlrt.Map{})),
			"log_line_steps": jsonValue(steps), "accent": map[string]any{"dark": accent.Dark, "light": accent.Light}})
	}
	d, ok := silentDict(b)
	if !ok {
		return flaskjson.NotObject(c)
	}
	incoming := get(d, "ui_prefs", d)
	if _, isMap := incoming.(yamlrt.Map); !isMap {
		return reply(400, map[string]any{"ok": false, "message": t(c, "ui_prefs must be an object")})
	}
	cur, _ := get(existing, "ui_prefs", yamlrt.Map{}).(yamlrt.Map)
	merged := append(yamlrt.Map(nil), cur...)
	for _, it := range settings.SanitizeUIPrefs(incoming) {
		merged = setItem(merged, it.Key, it.Value)
	}
	if err := a.Settings.Update(settings.Changes{{Key: "ui_prefs", Value: merged}}); err != nil {
		return flaskjson.ServerError(c)
	}
	return reply(200, map[string]any{"ok": true, "ui_prefs": jsonValue(merged)})
}

func setItem(m yamlrt.Map, k string, v any) yamlrt.Map {
	for i := range m {
		if m[i].Key == k {
			m[i].Value = v
			return m
		}
	}
	return append(m, yamlrt.Item{Key: k, Value: v})
}

func (a *API) saveLogLines(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, ok := flaskjson.Silent(b).(yamlrt.Map)
	if !ok {
		d = yamlrt.Map{}
	}
	steps, problem := settings.ParseLogLineSteps(get(d, "steps", nil))
	if len(steps) == 0 {
		var msg string
		switch problem {
		case "duplicate":
			msg = t(c, "Each line count must be different")
		case "range":
			msg = tf(c, "Each line count must be a whole number from 1 to %(max)s", i18n.Param{Key: "max", Value: settings.LogLineMax})
		default:
			msg = tf(c, "Give %(count)s line counts", i18n.Param{Key: "count", Value: int64(len(settings.DefaultLogLineSteps()))})
		}
		return reply(400, map[string]any{"ok": false, "error": msg})
	}
	if err := a.Settings.Update(settings.Changes{{Key: "log_line_steps", Value: steps}}); err != nil {
		return flaskjson.ServerError(c)
	}
	return reply(200, map[string]any{"ok": true, "steps": jsonValue(steps)})
}

var routeCheckIntervals = []int64{60, 300, 900, 1800}

const routeCheckDefault = int64(300)

func (a *API) saveRouteHealth(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, ok := silentDict(b)
	if !ok {
		return reply(400, map[string]any{"error": t(c, "Invalid request body")})
	}
	existing := a.Settings.Load()
	var enabled any
	if v, has := d.Get("enabled"); has {
		enabled = settings.Truthy(v)
	} else {
		enabled = get(existing, "route_check_enabled", true)
	}
	raw, has := d.Get("interval")
	if !has {
		raw = get(existing, "route_check_interval", routeCheckDefault)
	}
	n, err := settings.PyIntCall(raw)
	if err != nil {
		return reply(400, map[string]any{"error": t(c, "Interval must be a number of seconds")})
	}
	interval, small := n.(int64)
	valid := false
	for _, iv := range routeCheckIntervals {
		if small && interval == iv {
			valid = true
		}
	}
	if !valid {
		return reply(400, map[string]any{"error": tf(c, "Interval must be one of %(intervals)s seconds",
			i18n.Param{Key: "intervals", Value: "60, 300, 900, 1800"})})
	}
	if err := a.Settings.Update(settings.Changes{{Key: "route_check_enabled", Value: enabled}, {Key: "route_check_interval", Value: interval}}); err != nil {
		return flaskjson.ServerError(c)
	}
	return reply(200, map[string]any{"ok": true, "enabled": jsonValue(enabled), "interval": interval})
}

func strictDict(c *gate.Call, b flaskjson.Body) (yamlrt.Map, *gate.Reply) {
	d, ok := silentDict(b)
	if !b.Parsed || !ok {
		r := flaskjson.NotObject(c)
		return nil, &r
	}
	return d, nil
}

func (a *API) saveBackupRetention(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, refused := strictDict(c, b)
	if refused != nil {
		return *refused
	}
	n, err := settings.PyIntCall(get(d, "backup_keep_count", int64(0)))
	if err != nil {
		return reply(400, map[string]any{"error": t(c, "Invalid keep count")})
	}
	keep := settings.PyMaxZero(n)
	if err := a.Settings.Update(settings.Changes{{Key: "backup_keep_count", Value: keep}}); err != nil {
		c.Error().Printf("Backup retention save error")
		return reply(500, map[string]any{"error": err.Error()})
	}
	return reply(200, map[string]any{"success": true, "backup_keep_count": keep})
}

func (a *API) saveTabs(c *gate.Call, b flaskjson.Body) gate.Reply {
	d, refused := strictDict(c, b)
	if refused != nil {
		return *refused
	}
	existing := a.Settings.Load()
	cur, _ := get(existing, "visible_tabs", yamlrt.Map{}).(yamlrt.Map)
	vt := append(yamlrt.Map(nil), cur...)
	for _, tab := range settings.OptionalTabs {
		if v, has := d.Get(tab); has {
			vt = setItem(vt, tab, settings.Truthy(v))
		}
	}
	err := a.Settings.Save(settings.Changes{
		{Key: "domains", Value: get(existing, "domains", nil)},
		{Key: "cert_resolver", Value: get(existing, "cert_resolver", nil)},
		{Key: "traefik_api_url", Value: get(existing, "traefik_api_url", nil)},
		{Key: "auth_enabled", Value: get(existing, "auth_enabled", nil)},
		{Key: "password_hash", Value: get(existing, "password_hash", nil)},
		{Key: "visible_tabs", Value: vt},
	})
	if err != nil {
		c.Error().Printf("Tab settings save error")
		return reply(500, map[string]any{"error": err.Error()})
	}
	c.Info().Printf("Tab visibility updated by %s: %s", c.Remote(), settings.PyStr(vt))
	return reply(200, map[string]any{"success": true, "visible_tabs": jsonValue(vt)})
}
