package routes

import (
	"errors"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func StaticPlugins(path string) (list []any, problem string) {
	list = []any{}
	raw, err := fileio.ReadRegular(path, MaxFileBytes)
	switch {
	case errors.Is(err, fileio.ErrTooLarge):
		return list, TooLarge
	case err != nil:
		return list, "it cannot be opened as a file"
	case !utf8.Valid(raw):
		return list, "the file is not UTF-8 text"
	}
	data, problem := staticOrReason(raw)
	if problem != "" {
		return list, problem
	}
	plugins, problem := pluginSection(data)
	if problem != "" {
		return list, problem
	}
	for _, name := range plugins.Keys {
		entry, ok := plugins.M[name].(*Dict)
		if !ok {
			continue
		}
		field := func(k string, def any) any {
			v, _ := sendable(entry.GetOr(k, def))
			return Plain(v)
		}
		list = append(list, map[string]any{"name": name, "moduleName": field("moduleName", ""), "version": field("version", ""), "settings": field("settings", nil)})
	}
	return list, ""
}

func pluginSection(data any) (*Dict, string) {
	at := data
	for _, step := range []struct{ key, not string }{{"", "it is not a map of sections"}, {"experimental", "experimental is not a map"}, {"plugins", "experimental.plugins is not a map"}} {
		if step.key != "" {
			at = at.(*Dict).GetOr(step.key, nil)
		}
		if !showTrue(at) {
			return NewDict(), ""
		}
		if !isDict(at) {
			return nil, step.not
		}
	}
	return at.(*Dict), ""
}
