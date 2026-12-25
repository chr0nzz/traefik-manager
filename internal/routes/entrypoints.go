package routes

import (
	"errors"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"go.yaml.in/yaml/v3"
)

const (
	defaultProfile = "default"
	mwAtEntry      = "These entry points use it in the static config: %(points)s. Remove it there first, or their routes stop working"
	tlsUncovered   = "These routes have no TLS profile of their own and use %(name)s: %(routes)s"
	tlsEverywhere  = "Every route without a TLS profile of its own uses %(name)s"
	tlsNoCerts     = "Without it, these routes no longer ask for a client certificate"
	tlsFallback    = "Without it, these routes use the TLS defaults of Traefik"
	maxStaticText  = 4 << 20
)

type EntryPoint struct {
	Name        string
	Middlewares []string
	TLS         bool
	Options     string
}

func EntryPointsOf(text string) (points []EntryPoint, known bool) {
	if len(text) > maxStaticText {
		return nil, false
	}
	text = strings.TrimPrefix(text, "\ufeff")
	root, known := staticRoot(text)
	if !known {
		return nil, false
	}
	for _, block := range staticValues(root, "entryPoints") {
		block = target(block)
		if block == nil || block.Kind != yaml.MappingNode {
			continue
		}
		for i := 0; i+1 < len(block.Content); i += 2 {
			points = append(points, entryPoint(block.Content[i].Value, block.Content[i+1]))
		}
	}
	return points, true
}

func staticRoot(text string) (root *yaml.Node, known bool) {
	if strings.TrimSpace(text) == "" {
		return nil, true
	}
	if root, known = yamlRoot(text); known && (root == nil || root.Kind == yaml.MappingNode) {
		return root, true
	}
	return tomlRoot(text)
}

func yamlRoot(text string) (root *yaml.Node, known bool) {
	err := errors.New("not one document")
	func() {
		defer guard(&err, nil)
		doc, _, ok := countedDocument(NewBudget(), normalized([]byte(text)))
		if !ok {
			return
		}
		if err = nil; len(doc.Content) > 0 {
			root = doc.Content[0]
		}
	}()
	return root, err == nil
}

func entryPoint(name string, n *yaml.Node) EntryPoint {
	ep := EntryPoint{Name: name}
	for _, http := range staticValues(n, "http") {
		for _, list := range staticValues(http, "middlewares") {
			if list = target(list); list != nil && list.Kind != yaml.MappingNode {
				for _, item := range append(slices.Clone(list.Content), list) {
					if item = target(item); item != nil && item.Kind == yaml.ScalarNode && item.Value != "" && item.Tag != "!!null" {
						ep.Middlewares = append(ep.Middlewares, strings.Split(item.Value, ",")...)
					}
				}
			}
		}
		for _, tls := range staticValues(http, "tls") {
			if tls = target(tls); tls == nil || tls.Kind == yaml.ScalarNode && (tls.Tag == "!!null" || strings.EqualFold(tls.Value, "false")) {
				continue
			}
			ep.TLS = true
			for _, v := range staticValues(tls, "options") {
				if v = target(v); v != nil && v.Kind == yaml.ScalarNode && v.Tag != "!!null" {
					ep.Options = settings.PyStrip(v.Value)
				}
			}
		}
	}
	return ep
}

func (s *entityFiles) entryPoints() []EntryPoint {
	if s.points == nil {
		s.points = []EntryPoint{}
		if read := s.er.env.EntryPoints; read != nil {
			points, known := read()
			s.points, s.pointsHidden = append(s.points, points...), !known
		}
	}
	return s.points
}

func (s *entityFiles) pointsUsing(names func(ep EntryPoint) []string, name string) (out []string) {
	for _, ep := range s.entryPoints() {
		if slices.ContainsFunc(names(ep), func(ref string) bool { return ref != "" && qualified(settings.PyStrip(ref)) == name+ownProvider }) {
			out = append(out, ep.Name)
		}
	}
	return out
}

func (s *entityFiles) middlewarePoints(proto, name string) []string {
	if proto != "http" {
		return nil
	}
	return s.pointsUsing(func(ep EntryPoint) []string { return ep.Middlewares }, name)
}

func (s *entityFiles) profilePoints(name string) []string {
	return s.pointsUsing(func(ep EntryPoint) []string { return []string{ep.Options} }, name)
}

func isDefaultProfile(options any) bool {
	text := settings.PyStrip(refText(orBlank(options)))
	return text == "" || text == defaultProfile || text == defaultProfile+ownProvider
}

func orBlank(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func (s *entityFiles) onDefaultProfile(proto string, router *Dict) bool {
	if v, sent := router.Get("tls"); sent && v != nil {
		tls, isMap := v.(*Dict)
		return !isMap && truthy(v) || isMap && !truthy(tls.GetOr("passthrough", nil)) && isDefaultProfile(tls.GetOr("options", nil))
	}
	if proto != "http" {
		return false
	}
	wanted, _ := router.GetOr("entryPoints", nil).([]any)
	return slices.ContainsFunc(s.entryPoints(), func(ep EntryPoint) bool {
		return ep.TLS && isDefaultProfile(ep.Options) && (len(wanted) == 0 || slices.Contains(wanted, any(ep.Name)))
	})
}

func (s *entityFiles) losesDefaultProfile(def any) *EditResult {
	var routes []string
	for _, f := range s.list {
		for _, proto := range []string{"http", "tcp"} {
			routers := sectionOf(f.data, proto, "routers")
			for _, name := range routers.keys() {
				if s.onDefaultProfile(proto, asDict(routers.M[name])) {
					routes = append(routes, s.label(f, name))
				}
			}
		}
	}
	for _, key := range s.er.disabled.keys() {
		agent, id := snapshotScope(key)
		snap := asDict(s.er.disabled.M[key])
		if router := asDict(snap.GetOr("router", nil)); agent == s.agentID && router.Len() > 0 && s.onDefaultProfile(refText(snap.GetOr("protocol", "http")), router) {
			routes = append(routes, disabledRouterName(id))
		}
	}
	auth := asDict(asDict(def).GetOr("clientAuth", nil))
	kind := refText(orBlank(auth.GetOr("clientAuthType", nil)))
	asks := kind != "" && kind != noClientCA || kind == "" && truthy(auth.GetOr("caFiles", nil))
	if routes = sortedSet(routes); len(routes) == 0 && !asks {
		return nil
	}
	er := s.er
	msg := er.msg(tlsEverywhere, p("name", defaultProfile))
	if len(routes) > 0 {
		msg = er.msg(tlsUncovered, p("name", defaultProfile), p("routes", nameList(routes)))
	}
	after := tlsFallback
	if asks {
		after = tlsNoCerts
	}
	res := er.refused(409, msg+". "+er.msg(after))
	res.Body["needsConfirm"], res.Body["covers"], res.Body["clientCertificates"] = true, anyList(routes), asks
	return res
}
