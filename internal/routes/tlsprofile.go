package routes

import (
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func profileTexts(raw any) []string {
	var items []any
	switch x := raw.(type) {
	case string:
		items = []any{x}
	case []any:
		items = x
	}
	out := []string{}
	for _, item := range items {
		if s, ok := item.(string); ok {
			if s = settings.PyStrip(s); s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

func shownText(v any) string {
	if !truthy(v) {
		return ""
	}
	return refText(v)
}

func setPlain(d *Dict, key string, v any) {
	d.Set(key, v)
	delete(d.src, key)
}

func setOrDrop(d *Dict, key string, v any) {
	switch x := v.(type) {
	case []string:
		if len(x) > 0 {
			setPlain(d, key, anyList(x))
			return
		}
	case *Dict:
		if x.Len() > 0 {
			setPlain(d, key, x)
			return
		}
	default:
		if truthy(v) {
			setPlain(d, key, v)
			return
		}
	}
	popKey(d, key)
}

func editedProfile(profile *Dict, data yamlrt.Map, checked *tlsnames.Fields) (*Dict, *tlsnames.Invalid) {
	if bad := checked.CheckAgainst(func(field string) any { return profile.GetOr(field, nil) }); bad != nil {
		return nil, bad
	}
	type change struct {
		key   string
		value any
	}
	var changes []change
	for _, field := range tlsnames.FieldNames {
		v, sent := checked.Get(field)
		if !sent {
			continue
		}
		same := false
		switch x := v.(type) {
		case string:
			same = x == shownText(profile.GetOr(field, nil))
		case []string:
			same = slices.Equal(x, profileTexts(profile.GetOr(field, nil)))
		}
		if !same {
			changes = append(changes, change{field, v})
		}
	}
	if v, sent := data.Get("sniStrict"); sent {
		if on := settings.Truthy(v); on != truthy(profile.GetOr("sniStrict", nil)) {
			changes = append(changes, change{"sniStrict", on})
		}
	}
	if v, sent := data.Get("alpnProtocols"); sent {
		if list := profileTexts(v); !slices.Equal(list, profileTexts(profile.GetOr("alpnProtocols", nil))) {
			changes = append(changes, change{"alpnProtocols", list})
		}
	}
	auth, _ := profile.GetOr("clientAuth", nil).(*Dict)
	if auth == nil {
		auth = NewDict()
	}
	next := editedAuth(auth, data)
	if len(changes) == 0 && next == auth {
		return profile, nil
	}
	out := shallowCopy(profile)
	for _, c := range changes {
		setOrDrop(out, c.key, c.value)
	}
	if next != auth {
		setOrDrop(out, "clientAuth", next)
	}
	return out, nil
}

func editedAuth(auth *Dict, data yamlrt.Map) *Dict {
	oldType, oldFiles := shownText(auth.GetOr("clientAuthType", nil)), profileTexts(auth.GetOr("caFiles", nil))
	kind, files := oldType, oldFiles
	if _, sent := data.Get("clientAuthType"); sent {
		kind = bodyText(data, "clientAuthType")
	}
	if v, sent := data.Get("clientAuthCAs"); sent {
		files = profileTexts(v)
	}
	switch {
	case kind == oldType && slices.Equal(files, oldFiles):
		return auth
	case kind == noClientCA || kind == "" && (oldType != "" || len(oldFiles) == 0):
		return NewDict()
	}
	out := shallowCopy(auth)
	setOrDrop(out, "clientAuthType", kind)
	setOrDrop(out, "caFiles", files)
	return out
}
