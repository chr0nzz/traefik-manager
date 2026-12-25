package agenterrors

import (
	_ "embed"
	"encoding/json"
	"sort"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

//go:embed messages.json
var raw []byte

//go:embed raw.json
var rawEditor []byte

type message struct {
	ID     string            `json:"id"`
	Plural string            `json:"plural"`
	N      string            `json:"n"`
	Params map[string]string `json:"params"`
}

var messages = func() map[string]message {
	m := map[string]message{}
	for _, b := range [][]byte{raw, rawEditor} {
		if err := json.Unmarshal(b, &m); err != nil {
			panic(err)
		}
	}
	return m
}()

func Render(code string, params map[string]any, t *i18n.Translations) string {
	if !Known(code) {
		return code
	}
	return i18n.Render(Spec(code, params), t)
}

func Spec(code string, params map[string]any) *i18n.Spec {
	msg := messages[code]
	names := make([]string, 0, len(msg.Params))
	for k := range msg.Params {
		names = append(names, k)
	}
	sort.Strings(names)
	spec := &i18n.Spec{ID: msg.ID}
	for _, k := range names {
		spec.Params = append(spec.Params, i18n.Param{Key: k, Value: params[msg.Params[k]]})
	}
	return spec
}

func Known(code string) bool {
	_, ok := messages[code]
	return ok
}

func param(params any, key string) (any, bool) {
	m, _ := params.(yamlrt.Map)
	v, ok := m.Get(key)
	if !ok {
		return nil, false
	}
	if n, isInt := v.(int64); isInt {
		return n, true
	}
	return settings.PyStr(v), true
}

func Text(code, params any, fallback string, t *i18n.Translations) string {
	name, _ := code.(string)
	msg, ok := messages[name]
	if !ok || t == i18n.Null || t == nil {
		return fallback
	}
	spec := &i18n.Spec{ID: msg.ID}
	if msg.Plural != "" {
		v, ok := param(params, msg.N)
		if !ok {
			return fallback
		}
		n, err := settings.PyIntCall(v)
		count, isInt := n.(int64)
		if err != nil || !isInt {
			return fallback
		}
		spec.Plural, spec.N = &msg.Plural, count
	}
	names := make([]string, 0, len(msg.Params))
	for k := range msg.Params {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		v, ok := param(params, msg.Params[k])
		if !ok {
			return fallback
		}
		spec.Params = append(spec.Params, i18n.Param{Key: k, Value: v})
	}
	return i18n.Render(spec, t)
}

func Localize(body yamlrt.Map, t *i18n.Translations) yamlrt.Map {
	out := append(yamlrt.Map{}, body...)
	set := func(key, v string) {
		for i := range out {
			if out[i].Key == key {
				out[i].Value = v
			}
		}
	}
	code, hasCode := body.Get("code")
	if text, ok := value(body, "error").(string); ok && hasCode {
		set("error", Text(code, value(body, "params"), text, t))
	}
	if text, ok := value(body, "reason").(string); ok && settings.Truthy(value(body, "reason_code")) {
		set("reason", Text(value(body, "reason_code"), nil, text, t))
	}
	if list, ok := value(body, "unreadable").([]any); ok {
		told := make([]any, len(list))
		for i, item := range list {
			told[i] = item
			if m, isMap := item.(yamlrt.Map); isMap {
				told[i] = Localize(m, t)
			}
		}
		for i := range out {
			if out[i].Key == "unreadable" {
				out[i].Value = told
			}
		}
	}
	return out
}

func value(m yamlrt.Map, k string) any {
	v, _ := m.Get(k)
	return v
}
