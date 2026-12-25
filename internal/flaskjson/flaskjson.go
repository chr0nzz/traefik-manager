package flaskjson

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/jsonin"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	badRequest       = "The browser (or proxy) sent a request that this server could not understand."
	unsupportedMedia = "Did not attempt to load JSON data because the request Content-Type was not 'application/json'."
	internalError    = "The server encountered an internal error and was unable to complete your request. Either the server is overloaded or there is an error in the application."
)

type Body struct {
	IsJSON bool
	Parsed bool
	Value  any
}

func IsJSON(contentType string) bool {
	mt, _, _ := strings.Cut(contentType, ";")
	mt = strings.ToLower(strings.TrimSpace(mt))
	return mt == "application/json" || (strings.HasPrefix(mt, "application/") && strings.HasSuffix(mt, "+json"))
}

func Read(c *gate.Call) (Body, bool) {
	if !IsJSON(c.Request().Header.Get("Content-Type")) {
		return Body{}, true
	}
	return Forced(c)
}

func Forced(c *gate.Call) (Body, bool) {
	v, err := pyjson.Loads(c.Body)
	if err == nil {
		return Body{IsJSON: true, Parsed: true, Value: v}, true
	}
	if errors.Is(err, jsonin.ErrNotJSON) {
		return Body{IsJSON: true}, true
	}
	return Body{IsJSON: true}, Refuse(c, err)
}

func Refuse(c *gate.Call, err error) bool {
	t := c.T()
	text := t.Gettext("The request body is not valid JSON")
	switch {
	case errors.Is(err, jsonin.ErrNotFinite):
		text = t.Gettext("The request body holds NaN or Infinity, which JSON does not allow")
	case errors.Is(err, jsonin.ErrSurrogate):
		text = t.Gettext("The request body holds text that is not valid Unicode")
	case errors.Is(err, jsonin.ErrTooDeep):
		text = t.Gettext("The request body is nested too deeply")
	}
	return c.Refuse(400, gate.CodeBadRequest, text)
}

func Object(c *gate.Call, b Body) (Dict, bool) {
	d := AsDict(Silent(b))
	if !d.OK {
		return d, c.RefuseObject()
	}
	return d, true
}

type Dict struct {
	M  yamlrt.Map
	OK bool
}

func AsDict(v any) Dict {
	if !settings.Truthy(v) {
		return Dict{OK: true}
	}
	m, ok := v.(yamlrt.Map)
	return Dict{M: m, OK: ok}
}

func (d Dict) Get(k string, def any) any {
	if v, ok := d.M.Get(k); ok {
		return v
	}
	return def
}

func Silent(b Body) any {
	if !b.Parsed {
		return nil
	}
	return b.Value
}

func Strict(b Body) (any, *gate.Reply) {
	if !b.IsJSON {
		r := gate.HTMLError(415, "Unsupported Media Type", unsupportedMedia)
		return nil, &r
	}
	if !b.Parsed {
		r := gate.HTMLError(400, "Bad Request", badRequest)
		return nil, &r
	}
	return b.Value, nil
}

func NotObject(c *gate.Call) gate.Reply {
	c.RefuseObject()
	return c.Refusal()
}

func WrongType(c *gate.Call, field string) gate.Reply {
	c.RefuseField(field)
	return c.Refusal()
}

func ServerError(c *gate.Call) gate.Reply {
	c.FlaskError().Printf("Exception on %s [%s]", c.Path(), c.Request().Method)
	return gate.HTMLError(500, "Internal Server Error", internalError)
}

func HasSurrogateEscape(raw []byte) bool { return pyjson.HasSurrogateEscape(raw) }

func HasPythonExtras(raw []byte) bool { return pyjson.HasPythonExtras(raw) }

func DecodeValue(dec *json.Decoder) (any, error) { return pyjson.DecodeValue(dec) }

func PyJSONError(raw []byte) string { return pyjson.Error(raw) }
