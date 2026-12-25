package routes

import (
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	bodyEmpty   = "Middleware content is empty or invalid"
	bodyBlock   = "Paste the middleware body, or a full http:/tcp: block holding a single middleware"
	bodyMany    = "That block defines several middlewares - paste one at a time"
	bodyNoRules = "The middleware in that block has no configuration"
	bodyTCP     = "TCP middlewares support only ipAllowList and inFlightConn"
)

var tcpTypes = map[string]bool{"ipAllowList": true, "ipWhiteList": true, "inFlightConn": true}

func MiddlewareBody(text, proto string) (body *Dict, inProto string, problem *i18n.Spec, err error) {
	defer guard(&err, nil)
	if !utf8.ValidString(text) {
		stop("not text")
	}
	data, root, dup := staticValue([]byte(text))
	if dup {
		stop("duplicate keys: v1 shows the Python error")
	}
	if root != nil {
		plainTree(root)
	}
	body, inProto, msg := pickBody(data, proto)
	if msg != "" {
		return nil, "", &i18n.Spec{ID: msg}, nil
	}
	return body, inProto, nil, nil
}

func (er *editRun) middlewareBody(text, proto string) (*Dict, string, *i18n.Spec, error) {
	if !er.text {
		return MiddlewareBody(text, proto)
	}
	src, bad := yamlrt.ParseSource(text, er.r.hider, er.r.charge)
	if bad != nil {
		return nil, "", &i18n.Spec{ID: "Invalid YAML: %(error)s", Params: []i18n.Param{{Key: "error", Value: bad.Text()}}}, nil
	}
	values, ok := src.Values(er.r.budget.valueRoom())
	if !ok {
		refuse("raw_text_large", nil)
	}
	body, inProto, msg := pickBody(FromPlain(values), proto)
	if msg != "" {
		return nil, "", &i18n.Spec{ID: msg}, nil
	}
	return body, inProto, nil, nil
}

func pickBody(data any, proto string) (*Dict, string, string) {
	d, ok := data.(*Dict)
	if !ok || d.Len() == 0 {
		return nil, "", bodyEmpty
	}
	for _, wrapper := range protos {
		if !d.Has(wrapper) {
			continue
		}
		inner := asDict(asDict(d.M[wrapper]).GetOr("middlewares", nil))
		switch {
		case wrapper == "udp" || d.Len() != 1 || inner.Len() == 0:
			return nil, "", bodyBlock
		case inner.Len() > 1:
			return nil, "", bodyMany
		}
		if d, ok = inner.M[inner.Keys[0]].(*Dict); !ok || d.Len() == 0 {
			return nil, "", bodyNoRules
		}
		proto = wrapper
		break
	}
	if proto == "tcp" {
		for _, k := range d.Keys {
			if !tcpTypes[k] {
				return nil, "", bodyTCP
			}
		}
	}
	return d, proto, ""
}

func NameProblem(name string) *i18n.Spec {
	name = settings.PyStrip(name)
	switch {
	case name == "":
		return &i18n.Spec{ID: "Give it a name"}
	case name == "." || name == "..":
		return &i18n.Spec{ID: "That name is reserved"}
	case utf8.RuneCountInString(name) > 100:
		return &i18n.Spec{ID: "Keep the name to %(max)d characters or fewer", Params: []i18n.Param{{Key: "max", Value: int64(100)}}}
	case nameForbidden.MatchString(name):
		return &i18n.Spec{ID: "A name cannot contain any of these characters: %(chars)s", Params: []i18n.Param{{Key: "chars", Value: "@ / , : { }"}}}
	}
	return nil
}
