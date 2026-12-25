package channels

import (
	"regexp"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	nameMax = 60
	urlMax  = 500
	userMax = 100
)

var quietHours = regexp.MustCompile(`^(?:[01]\p{Nd}|2[0-3]):[0-5]\p{Nd}-(?:[01]\p{Nd}|2[0-3]):[0-5]\p{Nd}$`)

func Blank(id string) yamlrt.Map {
	cats := make([]any, len(settings.ChannelCategories))
	for i, c := range settings.ChannelCategories {
		cats[i] = c
	}
	return yamlrt.Map{
		{Key: "id", Value: id}, {Key: "name", Value: ""}, {Key: "kind", Value: ""}, {Key: "enabled", Value: true}, {Key: "url", Value: ""},
		{Key: "token", Value: ""}, {Key: "token2", Value: ""}, {Key: "username", Value: ""}, {Key: "password", Value: ""},
		{Key: "categories", Value: cats}, {Key: "min_severity", Value: "info"}, {Key: "digest", Value: "immediate"},
		{Key: "quiet_hours", Value: ""}, {Key: "break_through", Value: false},
	}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func text(v any) string { return settings.PyStrip(settings.PyStr(v)) }

func problem(id string, params ...i18n.Param) *i18n.Spec { return &i18n.Spec{ID: id, Params: params} }

func oneOf(id, param string, allowed []string) *i18n.Spec {
	return problem(id, i18n.Param{Key: param, Value: strings.Join(allowed, ", ")})
}

func Apply(data, base yamlrt.Map, requireKind bool) (yamlrt.Map, *i18n.Spec) {
	ch := append(yamlrt.Map(nil), base...)
	if raw, sent := data.Get("kind"); sent || requireKind {
		if !sent {
			raw = ""
		}
		kind := kindKey(raw)
		if !secreturl.In(settings.ChannelKinds, kind) {
			return nil, oneOf("kind must be one of: %(channel_kinds)s", "channel_kinds", settings.ChannelKinds)
		}
		ch = set(ch, "kind", kind)
	}
	if raw, sent := data.Get("categories"); sent {
		list, isList := raw.([]any)
		if !isList {
			return nil, problem("categories must be a list")
		}
		var unknown []string
		for _, c := range list {
			if s, isStr := c.(string); !isStr || !secreturl.In(settings.ChannelCategories, s) {
				unknown = append(unknown, settings.PyStr(c))
			}
		}
		if len(unknown) > 0 {
			return nil, problem("unknown categories: %(unknown)s", i18n.Param{Key: "unknown", Value: strings.Join(unknown, ", ")})
		}
		ch = set(ch, "categories", append([]any{}, list...))
	}
	if raw, sent := data.Get("min_severity"); sent {
		severity := kindKey(raw)
		if !secreturl.In(settings.ChannelSeverities, severity) {
			return nil, oneOf("min_severity must be one of: %(channel_severities)s", "channel_severities", settings.ChannelSeverities)
		}
		ch = set(ch, "min_severity", severity)
	}
	if raw, sent := data.Get("digest"); sent {
		digest := kindKey(raw)
		if !secreturl.In(settings.ChannelDigests, digest) {
			return nil, oneOf("digest must be one of: %(channel_digests)s", "channel_digests", settings.ChannelDigests)
		}
		ch = set(ch, "digest", digest)
	}
	if raw, sent := data.Get("quiet_hours"); sent {
		window := text(raw)
		if window != "" && !quietHours.MatchString(window) {
			return nil, problem("quiet_hours must be HH:MM-HH:MM, for example 23:00-07:00")
		}
		ch = set(ch, "quiet_hours", window)
	}
	if raw, sent := data.Get("name"); sent {
		ch = set(ch, "name", clip(text(raw), nameMax))
	}
	urlKept := true
	if raw, sent := data.Get("url"); sent {
		incoming := clip(text(raw), urlMax)
		if !strings.Contains(incoming, "***") {
			ch = set(ch, "url", incoming)
		} else if masked, isStr := secreturl.MaskChannelURL(settings.PyStr(get(base, "kind", "")), get(base, "url", "")).(string); !isStr || masked != incoming {
			return nil, problem("Type the full URL, or leave the masked one unchanged")
		}
		urlKept = strings.Contains(settings.PyStr(raw), "***")
	}
	if raw, sent := data.Get("username"); sent {
		ch = set(ch, "username", clip(text(raw), userMax))
	}
	for _, k := range []string{"enabled", "break_through"} {
		if raw, sent := data.Get(k); sent {
			ch = set(ch, k, settings.Truthy(raw))
		}
	}
	secretsKept := false
	for _, f := range Secrets {
		raw, sent := data.Get(f)
		typed := settings.PyStr(raw)
		if sent && typed != "***" {
			ch = set(ch, f, typed)
		}
		old := get(base, f, "")
		if settings.Truthy(old) && settings.PyStr(get(ch, f, "")) == settings.PyStr(old) && !(sent && typed != "" && typed != "***") {
			secretsKept = true
		}
	}
	if settings.Truthy(get(base, "kind", "")) && Moved(ch, base, urlKept, secretsKept) {
		return nil, problem("Re-enter the channel secrets when changing its URL or type")
	}
	return ch, nil
}

func Title(kind string) string {
	if kind == "" {
		return ""
	}
	return strings.ToUpper(kind[:1]) + pyurl.PyLower(kind[1:])
}

func Index(list []any, id string) int {
	for i, item := range list {
		if c, ok := item.(yamlrt.Map); ok && get(c, "id", nil) == any(id) {
			return i
		}
	}
	return -1
}
