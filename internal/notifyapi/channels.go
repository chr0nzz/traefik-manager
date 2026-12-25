package notifyapi

import (
	"errors"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/channels"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/policy"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	detailMax   = 200
	testMessage = "Traefik Manager test notification"
)

type Random interface{ TokenHex(n int) string }

var errSettings = errors.New("the settings cannot be read, so they are not written over")

func channelID(c *gate.Call) string {
	m, _ := policy.Default().Lookup(c.Request().Method, c.Path())
	return m.Vars["channel_id"]
}

func channelList(s yamlrt.Map) []any {
	list, _ := get(s, "notification_channels", nil).([]any)
	return list
}

func (a *API) editChannels(edit func(list []any) []any) error {
	unreadable := false
	_, err := a.Settings.Modify(func(cur yamlrt.Map) settings.Changes {
		if unreadable = cur == nil || a.Settings.Unreadable() != ""; unreadable {
			return nil
		}
		next := edit(append([]any{}, channelList(cur)...))
		if next == nil {
			return nil
		}
		return settings.Changes{{Key: "notification_channels", Value: next}}
	})
	if unreadable {
		return errSettings
	}
	return err
}

func refused(c *gate.Call, status int, spec *i18n.Spec) gate.Reply {
	return answer(status, map[string]any{"ok": false, "error": i18n.Render(spec, c.T())})
}

func unknownChannel(c *gate.Call) gate.Reply {
	return refused(c, 404, &i18n.Spec{ID: "Channel not found"})
}

func notSaved(c *gate.Call, err error) gate.Reply {
	c.Error().Printf("Failed to save the notification channels: %v", err)
	return flaskjson.ServerError(c)
}

func (a *API) savedChannel(id string, saved yamlrt.Map) gate.Reply {
	list := channelList(a.Settings.Load())
	if i := channels.Index(list, id); i >= 0 {
		saved = list[i].(yamlrt.Map)
	}
	return answer(200, map[string]any{"ok": true, "channel": traefikapi.Plain(channels.Redact(saved))})
}

func (a *API) channels(c *gate.Call) (gate.Reply, bool) {
	s, ok := a.settings()
	if !ok {
		return gate.Reply{}, false
	}
	return reply(200, map[string]any{"channels": traefikapi.Plain(channels.RedactAll(channelList(s)))})
}

func (a *API) createChannel(c *gate.Call, d yamlrt.Map) gate.Reply {
	id := "ch_" + a.Random.TokenHex(4)
	ch, problem := channels.Apply(d, channels.Blank(id), true)
	if problem != nil {
		return refused(c, 400, problem)
	}
	kind := str(get(ch, "kind", ""))
	name := str(get(ch, "name", ""))
	if name == "" {
		name = channels.Title(kind)
		for i := range ch {
			if ch[i].Key == "name" {
				ch[i].Value = name
			}
		}
	}
	if err := a.editChannels(func(list []any) []any { return append(list, ch) }); err != nil {
		return notSaved(c, err)
	}
	c.Info().Printf("Notification channel '%s' (%s) created by %s", notify.OneLine(name), kind, c.Remote())
	return a.savedChannel(id, ch)
}

func (a *API) updateChannel(c *gate.Call, d yamlrt.Map) gate.Reply {
	id := channelID(c)
	var ch yamlrt.Map
	var problem *i18n.Spec
	found := false
	err := a.editChannels(func(list []any) []any {
		i := channels.Index(list, id)
		if found = i >= 0; !found {
			return nil
		}
		if ch, problem = channels.Apply(d, list[i].(yamlrt.Map), false); problem != nil {
			return nil
		}
		list[i] = ch
		return list
	})
	switch {
	case err != nil:
		return notSaved(c, err)
	case !found:
		return unknownChannel(c)
	case problem != nil:
		return refused(c, 400, problem)
	}
	return a.savedChannel(id, ch)
}

func (a *API) deleteChannel(c *gate.Call) gate.Reply {
	id := channelID(c)
	found := false
	err := a.editChannels(func(list []any) []any {
		keep := []any{}
		for _, item := range list {
			if channels.Index([]any{item}, id) < 0 {
				keep = append(keep, item)
			}
		}
		if found = len(keep) != len(list); !found {
			return nil
		}
		return keep
	})
	if err != nil {
		return notSaved(c, err)
	}
	if !found {
		return unknownChannel(c)
	}
	c.Info().Printf("Notification channel %s deleted by %s", notify.OneLine(id), c.Remote())
	return answer(200, map[string]any{"ok": true})
}

func (a *API) testChannel(c *gate.Call) gate.Reply {
	list := channelList(a.Settings.Load())
	i := channels.Index(list, channelID(c))
	if i < 0 {
		return unknownChannel(c)
	}
	ch := list[i].(yamlrt.Map)
	if missing := notify.MissingFields(ch); len(missing) > 0 {
		return refused(c, 400, &i18n.Spec{ID: "Channel is missing %(missing)s", Params: []i18n.Param{{Key: "missing", Value: strings.Join(missing, ", ")}}})
	}
	ts := a.now().In(time.Local).Format("2006-01-02 15:04:05")
	ok, detail := a.Notify.Sender.Send(ch, "info", notify.DefaultTitle, testMessage, ts)
	if !ok {
		return answer(200, map[string]any{"ok": false, "error": clip(detail, detailMax)})
	}
	return answer(200, map[string]any{"ok": true, "detail": clip(detail, detailMax)})
}
