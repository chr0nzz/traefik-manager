package agentcfg

import (
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	maxUnreadable = 200
	maxReason     = 500
	maxFileName   = 255
)

type Unreadable struct {
	Name string

	code, params any
	text         string
}

func UnreadableFiles(raw []byte) []Unreadable {
	v, _ := DecodeJSON(raw)
	top, _ := v.(yamlrt.Map)
	return unreadableIn(top)
}

func unreadableIn(top yamlrt.Map) []Unreadable {
	lv, _ := top.Get("unreadable")
	list, _ := lv.([]any)
	var out []Unreadable
	for _, item := range list {
		m, _ := item.(yamlrt.Map)
		nv, _ := m.Get("name")
		name, _ := nv.(string)
		if name = configpaths.Basename(settings.PyStrip(name)); name == "" {
			continue
		}
		if len(out) == maxUnreadable {
			break
		}
		u := Unreadable{Name: cut(name, maxFileName)}
		u.code, _ = m.Get("code")
		u.params, _ = m.Get("params")
		ev, _ := m.Get("error")
		u.text, _ = ev.(string)
		out = append(out, u)
	}
	return out
}

func (u Unreadable) Reason(t *i18n.Translations) string {
	why := agenterrors.Text(u.code, u.params, u.text, t)
	if why == "" {
		why = t.Gettext("Could not read this file")
	}
	return cut(why, maxReason)
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
