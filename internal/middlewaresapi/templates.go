package middlewaresapi

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/mwtemplates"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const templatePrefix = "/api/mw/templates/"

func (a *API) templatesList(c *gate.Call) (gate.Reply, bool) {
	list := []any{}
	for _, t := range a.templates(c).List() {
		list = append(list, templateJSON(t))
	}
	return jsonReply(200, map[string]any{"templates": list})
}

func templateJSON(t mwtemplates.Template) map[string]any {
	return map[string]any{"id": t.ID, "name": t.Name, "yaml": t.YAML}
}

func templateID(c *gate.Call) (string, bool) {
	id, ok := strings.CutPrefix(c.Path(), templatePrefix)
	return id, ok && id != "" && !strings.Contains(id, "/")
}

func refusal(c *gate.Call, status int, text string) (gate.Reply, bool) {
	return jsonReply(status, map[string]any{"error": text})
}

func body(c *gate.Call) (d flaskjson.Dict, refused *gate.Reply, ok bool) {
	b, ok := flaskjson.Read(c)
	if !ok {
		return d, nil, false
	}
	if d = flaskjson.AsDict(flaskjson.Silent(b)); !d.OK {
		r, ok := refusal(c, 400, c.T().Gettext("Invalid request body"))
		return d, &r, ok
	}
	return d, nil, true
}

func (a *API) templateCreate(c *gate.Call) (gate.Reply, bool) {
	d, refused, ok := body(c)
	if !ok || refused != nil {
		return orEmpty(refused), ok
	}
	t, err := a.templates(c).Create(settings.PyStr(d.Get("name", "")), settings.PyStr(d.Get("yaml", "")))
	if err != nil {
		return templateError(c, err)
	}
	return jsonReply(200, map[string]any{"ok": true, "template": templateJSON(t)})
}

func (a *API) templateUpdate(c *gate.Call) (gate.Reply, bool) {
	id, ok := templateID(c)
	if !ok {
		return gate.NotFound(), true
	}
	d, refused, ok := body(c)
	if !ok || refused != nil {
		return orEmpty(refused), ok
	}
	field := func(key string) *string {
		v, sent := d.M.Get(key)
		if !sent {
			return nil
		}
		s := settings.PyStr(v)
		return &s
	}
	return templateDone(c, a.templates(c).Update(id, field("name"), field("yaml")))
}

func (a *API) templateDelete(c *gate.Call) (gate.Reply, bool) {
	id, ok := templateID(c)
	if !ok {
		return gate.NotFound(), true
	}
	return templateDone(c, a.templates(c).Delete(id))
}

func orEmpty(r *gate.Reply) gate.Reply {
	if r == nil {
		return gate.Reply{}
	}
	return *r
}

func templateDone(c *gate.Call, err error) (gate.Reply, bool) {
	if err != nil {
		return templateError(c, err)
	}
	return jsonReply(200, map[string]any{"ok": true})
}

func templateError(c *gate.Call, err error) (gate.Reply, bool) {
	var no *mwtemplates.RefusedError
	switch {
	case errors.Is(err, mwtemplates.ErrNoName):
		return refusal(c, 400, c.T().Gettext("name is required"))
	case errors.Is(err, mwtemplates.ErrNotFound):
		return refusal(c, 404, c.T().Gettext("Template not found"))
	case errors.As(err, &no):
		msg := i18n.Render(&i18n.Spec{ID: "%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
			Params: []i18n.Param{{Key: "file", Value: filepath.Base(no.Path)}, {Key: "error", Value: no.Reason()}}}, c.T())
		c.Error().Printf("The templates file was not saved: %s", no.Reason())
		return jsonReply(409, map[string]any{"ok": false, "error": msg, "message": msg})
	}
	c.Error().Printf("The templates file was not saved: %v", err)
	return refusal(c, 500, c.T().Gettext("Save failed"))
}
