package staticedit

import (
	"errors"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const FileName = "static config"

var patchCodes = map[yamlrt.PatchKind]string{
	yamlrt.FromAnchor:    "raw_from_anchor",
	yamlrt.SectionShape:  "raw_section_form",
	yamlrt.InlineComment: "raw_inline_comment",
	yamlrt.AnchorUsed:    "raw_anchor_used",
	yamlrt.PatchTooLarge: "raw_too_large",
}

type source struct {
	src    *yamlrt.Source
	before yamlrt.Map
	charge func(string) bool
	limit  int
}

func turnedDown(code string, params map[string]any) {
	panic(bail{&Refusal{Status: 409, Spec: agenterrors.Spec(code, params)}})
}

func unreadable(p *yamlrt.Problem) *Refusal {
	if p.Kind == yamlrt.TooLarge {
		return &Refusal{Status: 409, Spec: agenterrors.Spec("raw_too_large", map[string]any{"file": FileName})}
	}
	return &Refusal{Status: 409, Spec: &i18n.Spec{ID: "%(file)s cannot be read: %(error)s", Params: []i18n.Param{param("file", FileName), param("error", p.Text())}}}
}

func loose(budget *routes.Budget, text string) (*source, *yamlrt.Problem) {
	charge := func(hidden string) bool {
		_, ok := routes.ChargeYAML(budget, hidden)
		return ok
	}
	src, p := yamlrt.ParseSource(text, yamlrt.NoTemplates(), charge)
	if p != nil {
		return nil, p
	}
	limit := routes.ValueRoom(budget)
	before, ok := src.Values(limit)
	if !ok || !routes.ChargeText(budget, 7*len(text)) {
		return nil, &yamlrt.Problem{Kind: yamlrt.TooLarge}
	}
	return &source{src: src, before: before, charge: charge, limit: limit}, nil
}

func (e *editor) odd(path ...string) {
	if e.text == nil {
		stop()
	}
	turnedDown("raw_section_form", map[string]any{"file": FileName, "name": path[len(path)-1], "line": int64(e.text.src.PathLine(path...))})
}

func openText(budget *routes.Budget, text string) *editor {
	s, p := loose(budget, text)
	if p != nil {
		panic(bail{unreadable(p)})
	}
	if s.src.Root != nil && s.src.Root.Kind != yaml.MappingNode {
		refuse(400, "Static config is not a mapping")
	}
	doc, err := yamlrt.DocOf(s.before)
	if err != nil {
		stop()
	}
	return &editor{doc: doc, root: doc.Root, budget: budget, text: s}
}

func (e *editor) finishText() string {
	now, ok := yamlrt.ValuesOf(e.root, e.text.limit)
	if !ok {
		turnedDown("raw_too_large", map[string]any{"file": FileName})
	}
	text, p := e.text.src.Patch(e.text.before, now, yamlrt.PatchOptions{Sections: 1, Static: true, Charge: e.text.charge, Limit: e.text.limit})
	if p == nil {
		return text
	}
	code := patchCodes[p.Kind]
	if code == "" {
		code = "raw_unsafe"
	}
	turnedDown(code, map[string]any{"file": FileName, "name": p.Name, "line": int64(p.Line), "anchor": p.Anchor})
	return ""
}

func twice[T any](budget *routes.Budget, src string, run func(open func() *editor) T) (out T, err error) {
	before := *budget
	try := func(open func() *editor) (err error) {
		defer guard(&err)
		out = run(open)
		return nil
	}
	if err = try(func() *editor { return open(budget, src) }); !errors.Is(err, ErrUndecided) {
		return out, err
	}
	*budget = before
	if err = try(func() *editor { return openText(budget, src) }); errors.Is(err, ErrUndecided) {
		err = Unsafe
	}
	return out, err
}

func looseRoot(budget *routes.Budget, text string) (*yaml.Node, *yamlrt.Problem) {
	s, p := loose(budget, text)
	if p != nil {
		return nil, p
	}
	if s.src.Root == nil || s.src.Root.Kind != yaml.MappingNode {
		return s.src.Root, nil
	}
	doc, err := yamlrt.DocOf(s.before)
	if err != nil {
		return nil, &yamlrt.Problem{Kind: yamlrt.TooLarge}
	}
	return doc.Root, nil
}
