package notifyapi

import (
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	logMax = 300
	addMax = 2000
)

type API struct {
	Settings *settings.Store
	Notify   *notify.Store
	Random   Random
	Now      func() time.Time
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_notifications":        view(a.list),
		"api_notifications_state":  view(a.state),
		"api_notifications_clear":  action(a.clear),
		"api_notifications_log":    write{serve: a.log},
		"api_notifications_delete": write{serve: a.remove},
		"api_notifications_read":   write{serve: a.read},
		"api_notifications_add":    write{text: "message", serve: a.add},
		"api_notifications_update": write{serve: a.update},

		"api_notification_channels_list":   view(a.channels),
		"api_notification_channels_create": write{serve: a.createChannel},
		"api_notification_channels_update": write{serve: a.updateChannel},
		"api_notification_channels_delete": action(a.deleteChannel),
		"api_notification_channels_test":   action(a.testChannel),
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

type write struct {
	text  string
	serve func(c *gate.Call, d yamlrt.Map) gate.Reply
}

func (w write) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	v := flaskjson.Silent(b)
	d, isMap := v.(yamlrt.Map)
	if settings.Truthy(v) && !isMap {
		return c.RefuseObject()
	}
	if raw := get(d, w.text, nil); w.text != "" && settings.Truthy(raw) {
		if _, isStr := raw.(string); !isStr {
			return c.RefuseField(w.text)
		}
	}
	c.State = d
	return true
}

func (w write) Limits(c *gate.Call) []*gate.Limit { return nil }
func (w write) Serve(c *gate.Call) gate.Reply     { return w.serve(c, c.State.(yamlrt.Map)) }

type action func(c *gate.Call) gate.Reply

func (f action) Prepare(c *gate.Call) bool         { return true }
func (f action) Limits(c *gate.Call) []*gate.Limit { return nil }
func (f action) Serve(c *gate.Call) gate.Reply     { return f(c) }

func get(m yamlrt.Map, k string, def any) any {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
}

func str(v any) string { return settings.PyStr(v) }

func lowered(v any) string { return pyurl.PyLower(str(v)) }

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func reply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func answer(status int, v map[string]any) gate.Reply { return gate.JSONReply(status, v) }

func text(c *gate.Call, id string, params ...i18n.Param) string {
	return i18n.Render(&i18n.Spec{ID: id, Params: params}, c.T())
}

func locked(err error) bool {
	return errors.Is(err, notify.ErrUnreadable) || errors.Is(err, fs.ErrPermission)
}

func (a *API) settings() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func (a *API) list(c *gate.Call) (gate.Reply, bool) {
	out := []any{}
	for _, entry := range a.Notify.List() {
		shown := traefikapi.Plain(entry).(map[string]any)
		if spec, has := entry.Get("i18n"); has {
			delete(shown, "i18n")
			if notify.IsSpec(spec) {
				msg := ""
				if s, ok := notify.StoredSpec(spec); ok {
					msg = i18n.Render(s, c.T())
				}
				if msg != "" {
					shown["msg"] = msg
				} else if _, has := shown["msg"]; !has {
					shown["msg"] = ""
				}
			}
		}
		out = append(out, shown)
	}
	return reply(200, out)
}

func (a *API) state(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.settings()
	if !ok {
		return gate.Reply{}, false
	}
	marker := any(int64(0))
	if v := get(s, "notifications_read_until", nil); settings.Truthy(v) {
		if n, err := settings.PyIntCall(v); err == nil {
			marker = n
		}
	}
	entries := a.Notify.List()
	unread := 0
	for _, e := range entries {
		id, _ := settings.PyIntCall(get(e, "id", nil))
		if n, _ := id.(int64); settings.IntCmp(marker, n) < 0 {
			unread++
		}
	}
	return reply(200, map[string]any{"read_until": marker, "count": len(entries), "unread": unread})
}

func (a *API) clear(c *gate.Call) gate.Reply {
	return a.stored(c, a.Notify.Clear(), "Failed to clear the notifications")
}

func (a *API) stored(c *gate.Call, err error, what string) gate.Reply {
	switch {
	case err == nil:
		return answer(200, map[string]any{"ok": true})
	case locked(err):
		c.Error().Printf("%s: %v", what, err)
		return answer(503, map[string]any{"ok": false})
	}
	c.Error().Printf("%s: %v", what, err)
	return flaskjson.ServerError(c)
}

var types = map[string]bool{"info": true, "success": true, "warning": true, "error": true}

func knownType(v any) string {
	if t := lowered(v); types[t] {
		return t
	}
	return "info"
}

func knownCategory(v any) string {
	category := pyurl.PyLower(settings.PyStrip(str(v)))
	for _, k := range settings.ChannelCategories {
		if k == category {
			return category
		}
	}
	return "config"
}

func (a *API) log(c *gate.Call, d yamlrt.Map) gate.Reply {
	msg := settings.PyStrip(clip(str(get(d, "message", "")), logMax))
	if msg == "" {
		return answer(400, map[string]any{"ok": false})
	}
	stored := a.Notify.Add(knownType(get(d, "type", "info")), notify.Plain(msg), knownCategory(get(d, "category", "")), false)
	return answer(200, map[string]any{"ok": true, "stored": stored})
}

func (a *API) add(c *gate.Call, d yamlrt.Map) gate.Reply {
	msg, _ := get(d, "message", nil).(string)
	msg = clip(settings.PyStrip(msg), addMax)
	if msg == "" {
		return answer(400, map[string]any{"ok": false, "error": text(c, "message required")})
	}
	a.Notify.Add(knownType(get(d, "type", "info")), notify.Plain(msg), knownCategory(get(d, "category", "")), true)
	return answer(200, map[string]any{"ok": true})
}

func (a *API) update(c *gate.Call, d yamlrt.Map) gate.Reply {
	version := get(d, "version", "")
	if !settings.Truthy(version) {
		return answer(200, map[string]any{"ok": true})
	}
	switch version.(type) {
	case int64, float64, json.Number:
	default:
		version = str(version)
	}
	product := "Traefik"
	if get(d, "product", nil) == any("manager") {
		product = "Traefik Manager"
	}
	a.Notify.Add("info", notify.Translated(&i18n.Spec{ID: "%(product)s v%(version)s is available - update now",
		Params: []i18n.Param{{Key: "product", Value: product}, {Key: "version", Value: version}}}), "update", true)
	return answer(200, map[string]any{"ok": true})
}

func (a *API) remove(c *gate.Call, d yamlrt.Map) gate.Reply {
	const failed = "Failed to delete the notification"
	missing := func() gate.Reply {
		return answer(404, map[string]any{"ok": false, "message": text(c, "Notification not found")})
	}
	if raw, has := d.Get("id"); has {
		n, err := settings.PyIntCall(raw)
		id, small := n.(int64)
		if err != nil || !small {
			return missing()
		}
		found, werr := a.Notify.DeleteByID(id)
		if !found || locked(werr) {
			if werr != nil {
				c.Error().Printf("%s: %v", failed, werr)
			}
			return missing()
		}
		return a.stored(c, werr, failed)
	}
	raw := get(d, "ts", "")
	if !settings.Truthy(raw) {
		return answer(400, map[string]any{"ok": false, "message": text(c, "Missing id or ts")})
	}
	ts, isStr := raw.(string)
	if !isStr {
		return flaskjson.WrongType(c, "ts")
	}
	return a.stored(c, a.Notify.DeleteFirst(ts), failed)
}

func (a *API) read(c *gate.Call, d yamlrt.Map) gate.Reply {
	var marker any
	if settings.Truthy(get(d, "all", nil)) {
		marker = a.Notify.HighestID()
	} else {
		n, err := settings.PyIntCall(get(d, "id", nil))
		if err != nil {
			return answer(400, map[string]any{"ok": false, "message": text(c, "Missing id or all")})
		}
		marker = settings.PyMaxZero(n)
	}
	if err := a.Settings.Update(settings.Changes{{Key: "notifications_read_until", Value: marker}}); err != nil {
		c.Error().Printf("Failed to store the read marker: %v", err)
		return flaskjson.ServerError(c)
	}
	return answer(200, map[string]any{"ok": true, "read_until": marker})
}
