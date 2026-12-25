package staticedit

import (
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func CurrentText(req yamlrt.Map) (text string, err error) {
	defer guard(&err)
	v, _ := req.Get("current_raw")
	text, ok := v.(string)
	if !ok && settings.Truthy(v) {
		badInput()
	}
	return text, nil
}

func FromRequest(req yamlrt.Map) (ed Edit, err error) {
	defer guard(&err)
	p := payload{req}
	name := func(key string, def any) string { return settings.PyStrip(settings.PyStr(p.get(key, def))) }
	ed.Name = name("name", "")
	ed.OldName = name("old_name", ed.Name)
	action, section := p.get("action", ""), p.get("section", "")
	if !settings.Truthy(action) || !settings.Truthy(section) || (action != actionSet && action != actionRemove && ed.Name == "") {
		refuse(400, "Missing required fields")
	}
	var ok1, ok2, ok3 bool
	ed.Action, ok1 = action.(string)
	ed.Section, ok2 = section.(string)
	ed.Data, ok3 = p.get("data", yamlrt.Map{}).(yamlrt.Map)
	if !ok1 || !ok2 {
		refuse(400, "Unknown section: %(section)s", param("section", settings.PyRepr(section)))
	}
	if !ok3 {
		badInput()
	}
	return ed, nil
}

func PreviewRequest(req yamlrt.Map) Preview {
	p := payload{req}
	return Preview{EntryPoint: p.text("entrypoint"), Cloudflare: p.on("cloudflare", false), Private: p.on("private", false), Custom: p.get("custom_cidrs", []any{})}
}
