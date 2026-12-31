package routes

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

type StaticNotes struct {
	Filtered, Internals bool
	HTTP, TCP           *StaticTransport
}

type StaticTransport struct {
	MinVersion string
	Curves     []string
}

func StaticNotesOf(text string) (notes StaticNotes, known bool) {
	if len(text) > maxStaticText {
		return notes, false
	}
	root, known := staticRoot(strings.TrimPrefix(text, "\ufeff"))
	if !known {
		return notes, false
	}
	for _, log := range staticValues(root, "accessLog") {
		for _, filters := range staticValues(log, "filters") {
			if filters = target(filters); filters != nil && len(filters.Content) > 0 {
				notes.Filtered = true
			}
		}
		for _, v := range staticValues(log, "addInternals") {
			notes.Internals = strings.EqualFold(wordOf(v), "true")
		}
	}
	for _, st := range staticValues(root, "serversTransport") {
		notes.HTTP = staticTransport(st)
	}
	for _, st := range staticValues(root, "tcpServersTransport") {
		for _, tls := range staticValues(st, "tls") {
			notes.TCP = staticTransport(tls)
		}
	}
	return notes, true
}

func wordOf(n *yaml.Node) string {
	if n = target(n); n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

func staticTransport(n *yaml.Node) *StaticTransport {
	out := &StaticTransport{}
	for _, v := range staticValues(n, "minVersion") {
		out.MinVersion = wordOf(v)
	}
	for _, list := range staticValues(n, "curvePreferences") {
		if list = target(list); list != nil && list.Kind == yaml.SequenceNode {
			for _, item := range list.Content {
				out.Curves = append(out.Curves, wordOf(item))
			}
		}
	}
	return out
}

type TransportInfo struct {
	Name, Kind, File, MinVersion string
	Curves                       []string
}

func Transports(files []*Parsed) (out []TransportInfo) {
	for _, f := range files {
		for _, kind := range []string{"http", "tcp"} {
			all := sectionOf(f.Display, kind, "serversTransports")
			for _, name := range all.keys() {
				def := asDict(all.M[name])
				if kind == "tcp" {
					def = asDict(def.GetOr("tls", nil))
				}
				info := TransportInfo{Name: name, Kind: kind, File: pyBasename(f.Path)}
				info.MinVersion, _ = def.GetOr("minVersion", "").(string)
				list, _ := def.GetOr("curvePreferences", nil).([]any)
				for _, c := range list {
					if s, ok := c.(string); ok {
						info.Curves = append(info.Curves, s)
					}
				}
				out = append(out, info)
			}
		}
	}
	return out
}
