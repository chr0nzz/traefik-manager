package channels

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var Secrets = []string{"token", "token2", "password"}

func get(m yamlrt.Map, k string, def any) any {
	if v, ok := m.Get(k); ok {
		return v
	}
	return def
}

func set(m yamlrt.Map, k string, v any) yamlrt.Map {
	for i := range m {
		if m[i].Key == k {
			m[i].Value = v
			return m
		}
	}
	return append(m, yamlrt.Item{Key: k, Value: v})
}

func kindKey(v any) string { return pyurl.PyLower(settings.PyStrip(settings.PyStr(v))) }

func Redact(c yamlrt.Map) yamlrt.Map {
	r := append(yamlrt.Map(nil), c...)
	for _, f := range Secrets {
		masked := ""
		if settings.Truthy(get(r, f, nil)) {
			masked = "***"
		}
		r = set(r, f, masked)
	}
	return set(r, "url", secreturl.MaskChannelURL(get(r, "kind", ""), get(r, "url", "")))
}

func RedactAll(v any) []any {
	list, _ := v.([]any)
	out := []any{}
	for _, item := range list {
		if c, ok := item.(yamlrt.Map); ok {
			out = append(out, Redact(c))
		}
	}
	return out
}

func Moved(c, old yamlrt.Map, urlKept, secretsKept bool) bool {
	oldKind, newKind := kindKey(get(old, "kind", "")), kindKey(get(c, "kind", ""))
	if urlKept && secreturl.In(secreturl.SecretURLKinds, oldKind) && settings.Truthy(get(old, "url", nil)) && newKind != oldKind {
		return true
	}
	if !secretsKept {
		return false
	}
	if newKind != oldKind {
		return true
	}
	return secreturl.In(secreturl.URLKinds, newKind) && !secreturl.Same(get(c, "url", ""), get(old, "url", ""))
}

func MergeSecrets(incoming []any, existing any) ([]any, bool) {
	byID := map[string]yamlrt.Map{}
	if list, ok := existing.([]any); ok {
		for _, item := range list {
			if c, ok := item.(yamlrt.Map); ok {
				byID[settings.PyStr(get(c, "id", ""))] = c
			}
		}
	}
	out := []any{}
	moved := false
	for _, item := range incoming {
		c, ok := item.(yamlrt.Map)
		if !ok {
			continue
		}
		c = append(yamlrt.Map(nil), c...)
		old := byID[settings.PyStr(get(c, "id", ""))]
		urlKept := strings.Contains(settings.PyStr(get(c, "url", "")), "***")
		if urlKept {
			masked := secreturl.MaskChannelURL(settings.PyStr(get(old, "kind", "")), get(old, "url", ""))
			if m, isStr := masked.(string); !isStr || settings.PyStrip(settings.PyStr(get(c, "url", ""))) != m {
				moved = true
			}
			c = set(c, "url", get(old, "url", ""))
		}
		kept := false
		for _, f := range Secrets {
			if v := settings.PyStr(get(c, f, "")); v == "" || v == "***" {
				c = set(c, f, get(old, f, ""))
				kept = kept || settings.Truthy(get(old, f, nil))
			}
		}
		if len(old) > 0 && Moved(c, old, urlKept, kept) {
			moved = true
		}
		out = append(out, c)
	}
	return out, moved
}
