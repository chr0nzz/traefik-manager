package routes

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

func EntryPointMiddlewares(path string) (out *Dict, err error) {
	defer guard(&err, nil)
	data := staticData(path)
	return epMap(data), nil
}

func CertResolvers(path string) (names []string, known bool) {
	return resolversIn(staticData(path))
}

func CertResolversOf(text string) (names []string, known bool) {
	if len(text) > MaxFileBytes || !utf8.ValidString(text) {
		return nil, false
	}
	return resolversIn(shownStatic([]byte(text)))
}

func resolversIn(data any) (names []string, known bool) {
	cfg, _ := data.(*Dict)
	resolvers, ok := cfg.GetOr("certificatesResolvers", nil).(*Dict)
	if !ok || resolvers.Len() == 0 {
		return nil, false
	}
	for _, k := range resolvers.Keys {
		if k = stripPy(k); k != "" {
			names = append(names, k)
		}
	}
	return names, true
}

func staticData(path string) any {
	if path == "" {
		return nil
	}
	raw, err := fileio.ReadRegular(path, MaxFileBytes)
	if err != nil || !utf8.Valid(raw) {
		return nil
	}
	return shownStatic(raw)
}

func shownStatic(raw []byte) any {
	data, _ := staticOrReason(raw)
	return data
}

func staticOrReason(raw []byte) (data any, problem string) {
	var err error
	dup := false
	func() {
		defer guard(&err, nil)
		data, _, dup = staticValue(raw)
	}()
	if err == nil && !dup {
		return data, ""
	}
	cfg, err := ownfile.ParseConfig(trimMark(normalized(raw)), int(RequestBudget/valueCost))
	switch {
	case errors.Is(err, ownfile.ErrTooManyValues):
		return nil, TooLarge
	case err != nil:
		return nil, err.Error()
	case cfg.Twice != "":
		return nil, fmt.Sprintf("line %d: the key %q is given twice", cfg.Line, cfg.Twice)
	}
	c := &converter{ctx: noContext, restorer: yamlrt.NewRestorer(nil), req: NewBudget()}
	func() {
		defer guard(&err, nil)
		data = c.wide(cfg.Value)
	}()
	if err != nil {
		return nil, TooLarge
	}
	return data, ""
}

func staticValue(raw []byte) (data any, root *yaml.Node, dup bool) {
	src := normalized(raw)
	for _, r := range src {
		if !printable(r) {
			stop("not printable")
		}
	}
	req := NewBudget()
	docNode, prepaid, ok := countedDocument(req, src)
	if !ok {
		stop("not one document")
	}
	if docNode.Kind == 0 || len(docNode.Content) == 0 {
		if settings.UnusualText(src) != "" {
			stop("unusual text")
		}
		return nil, nil, false
	}
	if settings.UnusualYAML(src, docNode) != "" {
		stop("unusual YAML")
	}
	c := &converter{ctx: context.Background(), restorer: yamlrt.NewRestorer(nil), budget: 2*len(src) + 1<<20, req: req, prepaid: prepaid}
	root = docNode.Content[0]
	data = c.value(root, 0)
	return data, root, c.dup
}

func epMap(data any) *Dict {
	empty := NewDict()
	if !showTrue(data) {
		return empty
	}
	cfg, ok := data.(*Dict)
	if !ok {
		return empty
	}
	eps, ok := cfg.GetOr("entryPoints", NewDict()).(*Dict)
	if !ok {
		return empty
	}
	result := NewDict()
	for _, name := range eps.Keys {
		v := eps.M[name]
		if !showTrue(v) {
			continue
		}
		ep, ok := v.(*Dict)
		if !ok {
			return empty
		}
		h, ok := ep.GetOr("http", NewDict()).(*Dict)
		if !ok {
			return empty
		}
		mws := h.GetOr("middlewares", []any{})
		if !showTrue(mws) {
			continue
		}
		var items []any
		switch x := mws.(type) {
		case []any, string, *Dict:
			items = showItems(x)
		default:
			return empty
		}
		list := make([]any, 0, len(items))
		for _, m := range items {
			list = append(list, showStr(m))
		}
		result.Set(name, list)
	}
	return result
}
