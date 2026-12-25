package main

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"regexp"
	"sort"
	"strings"
)

type function struct {
	name   string
	object types.Object
	params []types.Object
	last   bool
	body   *ast.BlockStmt
	lit    *ast.FuncLit
	recv   types.Type
}

type call struct {
	expr *ast.CallExpr
	in   *source
}

type assigned struct {
	expr  ast.Expr
	index int
	each  bool
}

type tracer struct {
	*program
	allowed map[string]string
	used    map[string]bool

	inside    map[ast.Expr]*source
	functions map[types.Object]*function
	literals  map[*ast.FuncLit]*function
	owner     map[types.Object]*function
	calls     map[types.Object][]call
	values    map[types.Object][]assigned
	asValue   map[types.Object][]token.Pos
	holders   map[types.Object][]types.Object
	abstract  []*types.Func

	messages []message
	errors   map[string]bool
}

type piece struct {
	text  string
	known bool
	param types.Object
}

type sink struct {
	at      token.Pos
	helper  string
	id      []piece
	context []piece
	plural  []piece
	hasForm bool
	given   *given
}

type given struct {
	names  map[string]bool
	open   bool
	loose  bool
	params []types.Object
}

func (t *tracer) fail(at token.Pos, format string, args ...any) {
	t.errors[t.where(at)+": "+fmt.Sprintf(format, args...)] = true
}

func newTracer(p *program, allowed map[string]string) *tracer {
	t := &tracer{program: p, allowed: allowed, used: map[string]bool{}, inside: map[ast.Expr]*source{},
		functions: map[types.Object]*function{}, literals: map[*ast.FuncLit]*function{}, owner: map[types.Object]*function{},
		calls: map[types.Object][]call{}, values: map[types.Object][]assigned{}, asValue: map[types.Object][]token.Pos{},
		holders: map[types.Object][]types.Object{}, errors: map[string]bool{}}
	for _, s := range p.packages {
		for _, file := range s.files {
			t.index(s, file)
		}
	}
	for object, all := range t.values {
		for _, a := range all {
			if a.index >= 0 || a.each {
				continue
			}
			if lit, ok := ast.Unparen(a.expr).(*ast.FuncLit); ok && t.literals[lit] != nil {
				t.literals[lit].object = object
				t.functions[object] = t.literals[lit]
			}
			if named := t.object(a.expr); named != nil && t.functions[named] != nil {
				t.holders[named] = append(t.holders[named], object)
			}
		}
	}
	return t
}

func (t *tracer) object(e ast.Expr) types.Object {
	s := t.inside[e]
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		if s = t.inside[x]; s == nil {
			return nil
		}
		if o := s.info.Uses[x]; o != nil {
			return origin(o)
		}
		return origin(s.info.Defs[x])
	case *ast.SelectorExpr:
		if s = t.inside[x]; s == nil {
			return nil
		}
		if sel := s.info.Selections[x]; sel != nil {
			return origin(sel.Obj())
		}
		return origin(s.info.Uses[x.Sel])
	}
	return nil
}

func origin(o types.Object) types.Object {
	switch x := o.(type) {
	case *types.Func:
		return x.Origin()
	case *types.Var:
		return x.Origin()
	}
	return o
}

func (t *tracer) index(s *source, file *ast.File) {
	fields := func(f *function, list *ast.FieldList) {
		for _, field := range list.List {
			_, f.last = field.Type.(*ast.Ellipsis)
			for _, name := range field.Names {
				o := s.info.Defs[name]
				f.params = append(f.params, o)
				if o != nil {
					t.owner[o] = f
				}
			}
			if len(field.Names) == 0 {
				f.params = append(f.params, nil)
			}
		}
	}
	callee := map[ast.Expr]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			t.inside[e] = s
		}
		switch x := n.(type) {
		case *ast.FuncDecl:
			f := &function{name: s.path + "." + x.Name.Name, object: s.info.Defs[x.Name], body: x.Body}
			if x.Recv != nil {
				f.recv = f.object.Type().(*types.Signature).Recv().Type()
			}
			fields(f, x.Type.Params)
			t.functions[f.object] = f
		case *ast.FuncLit:
			f := &function{name: "a function without a name", body: x.Body, lit: x}
			fields(f, x.Type.Params)
			t.literals[x] = f
		case *ast.InterfaceType:
			for _, m := range x.Methods.List {
				for _, name := range m.Names {
					if fn, ok := s.info.Defs[name].(*types.Func); ok {
						t.abstract = append(t.abstract, fn)
					}
				}
			}
		case *ast.CallExpr:
			callee[ast.Unparen(x.Fun)] = true
		}
		return true
	})
	set := func(left ast.Expr, a assigned) {
		if o := t.object(left); o != nil {
			t.values[o] = append(t.values[o], a)
		} else if at, ok := ast.Unparen(left).(*ast.IndexExpr); ok {
			if o := t.object(at.X); o != nil {
				t.values[o] = append(t.values[o], assigned{expr: &ast.CompositeLit{Elts: []ast.Expr{a.expr}, Lbrace: a.expr.Pos()}, index: -1})
			}
		}
	}
	assign := func(left, right []ast.Expr) {
		for i, l := range left {
			if len(left) == len(right) {
				set(l, assigned{expr: right[i], index: -1})
			} else if len(right) == 1 {
				set(l, assigned{expr: right[0], index: i})
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if o := t.object(x.Fun); o != nil {
				t.calls[o] = append(t.calls[o], call{x, s})
			}
		case *ast.Ident, *ast.SelectorExpr:
			e := n.(ast.Expr)
			if callee[e] {
				if sel, ok := e.(*ast.SelectorExpr); ok {
					callee[sel.Sel] = true
				}
				return true
			}
			if sel, ok := e.(*ast.SelectorExpr); ok {
				callee[sel.Sel] = true
			}
			if o, ok := t.object(e).(*types.Func); ok && s.info.Defs[lastIdent(e)] == nil {
				t.asValue[o] = append(t.asValue[o], e.Pos())
			}
		case *ast.AssignStmt:
			if x.Tok == token.ADD_ASSIGN {
				set(x.Lhs[0], assigned{expr: &ast.BinaryExpr{X: x.Lhs[0], Op: token.ADD, Y: x.Rhs[0], OpPos: x.TokPos}, index: -1})
			} else {
				assign(x.Lhs, x.Rhs)
			}
		case *ast.ValueSpec:
			if len(x.Values) > 0 {
				left := make([]ast.Expr, len(x.Names))
				for i, name := range x.Names {
					left[i] = name
				}
				assign(left, x.Values)
			}
		case *ast.RangeStmt:
			if x.Value != nil {
				set(x.Value, assigned{expr: x.X, index: -1, each: true})
			}
		case *ast.CompositeLit:
			st, ok := under(s.info.Types[x].Type).(*types.Struct)
			if !ok {
				return true
			}
			for i, e := range x.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if o := origin(s.info.Uses[kv.Key.(*ast.Ident)]); o != nil {
						t.values[o] = append(t.values[o], assigned{expr: kv.Value, index: -1})
					}
				} else {
					o := origin(st.Field(i))
					t.values[o] = append(t.values[o], assigned{expr: e, index: -1})
				}
			}
		}
		return true
	})
}

func lastIdent(e ast.Expr) *ast.Ident {
	switch x := e.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		return x.Sel
	}
	return nil
}

func under(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	return t.Underlying()
}

type untraced struct {
	at  token.Pos
	why string
}

func (u untraced) Error() string { return u.why }

type visit struct {
	node  ast.Expr
	index int
	each  bool
}

func (t *tracer) trace(e ast.Expr) ([]piece, error) {
	return t.follow(e, -1, map[visit]bool{})
}

func (t *tracer) follow(e ast.Expr, index int, seen map[visit]bool) ([]piece, error) {
	key := visit{e, index, false}
	if seen[key] {
		return nil, nil
	}
	seen[key] = true
	refuse := func(why string) ([]piece, error) { return nil, untraced{e.Pos(), why} }
	if s := t.inside[e]; s != nil {
		if v := s.info.Types[e].Value; v != nil && v.Kind() == constant.String {
			return []piece{{text: constant.StringVal(v), known: true}}, nil
		}
		if s.info.Types[e].IsNil() {
			return nil, nil
		}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return t.follow(x.X, index, seen)
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return t.follow(x.X, index, seen)
		}
	case *ast.StarExpr:
		return t.follow(x.X, index, seen)
	case *ast.TypeAssertExpr:
		return t.follow(x.X, index, seen)
	case *ast.BinaryExpr:
		return refuse("the text is built with +, write each text out")
	case *ast.IndexExpr:
		return t.elements(x.X, seen)
	case *ast.Ident, *ast.SelectorExpr:
		o := t.object(e)
		if o == nil {
			break
		}
		if t.owner[o] != nil {
			if len(t.values[o]) > 0 {
				return refuse("the parameter " + o.Name() + " is changed in the function")
			}
			return []piece{{param: o}}, nil
		}
		return t.all(e, o, seen)
	case *ast.CallExpr:
		return t.result(x, index, seen)
	}
	return refuse("the text is not a constant")
}

func (t *tracer) all(e ast.Expr, o types.Object, seen map[visit]bool) ([]piece, error) {
	if _, ok := o.(*types.Var); !ok || len(t.values[o]) == 0 {
		return nil, untraced{e.Pos(), "the text is not a constant"}
	}
	var out []piece
	for _, a := range t.values[o] {
		var got []piece
		var err error
		if a.each {
			got, err = t.elements(a.expr, seen)
		} else {
			got, err = t.follow(a.expr, a.index, seen)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

func (t *tracer) elements(e ast.Expr, seen map[visit]bool) ([]piece, error) {
	key := visit{e, -1, true}
	if seen[key] {
		return nil, nil
	}
	seen[key] = true
	switch x := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		var out []piece
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			got, err := t.follow(elt, -1, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, got...)
		}
		return out, nil
	case *ast.Ident, *ast.SelectorExpr:
		o := t.object(x.(ast.Expr))
		if o == nil || t.owner[o] != nil || len(t.values[o]) == 0 {
			break
		}
		var out []piece
		for _, a := range t.values[o] {
			if a.each || a.index >= 0 {
				return nil, untraced{e.Pos(), "the text is not a constant"}
			}
			got, err := t.elements(a.expr, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, got...)
		}
		return out, nil
	}
	return nil, untraced{e.Pos(), "the text is not a constant"}
}

func (t *tracer) result(x *ast.CallExpr, index int, seen map[visit]bool) ([]piece, error) {
	s := t.inside[x]
	if s != nil && s.info.Types[x.Fun].IsType() && len(x.Args) == 1 {
		return t.follow(x.Args[0], -1, seen)
	}
	o := t.object(x.Fun)
	if o != nil && o.Pkg() != nil && o.Pkg().Path() == "fmt" {
		return nil, untraced{x.Pos(), "the text is built with " + o.Name() + ", use named placeholders and Params"}
	}
	f := t.functions[o]
	if o == nil || f == nil || f.body == nil {
		return nil, untraced{x.Pos(), "the text is not a constant"}
	}
	var out []piece
	var failed error
	ast.Inspect(f.body, func(n ast.Node) bool {
		if _, inner := n.(*ast.FuncLit); inner || failed != nil {
			return false
		}
		r, ok := n.(*ast.ReturnStmt)
		if !ok {
			return true
		}
		var got []piece
		switch {
		case len(r.Results) == 0:
			failed = untraced{r.Pos(), "the text is not a constant"}
		case index < 0:
			got, failed = t.follow(r.Results[0], -1, seen)
		case len(r.Results) == 1:
			got, failed = t.follow(r.Results[0], index, seen)
		default:
			got, failed = t.follow(r.Results[index], -1, seen)
		}
		for _, p := range got {
			if p.known || t.owner[p.param] != f {
				out = append(out, p)
				continue
			}
			if arg := argument(x, f, p.param); arg != nil && failed == nil {
				var more []piece
				more, failed = t.trace(arg)
				out = append(out, more...)
			}
		}
		return true
	})
	return out, failed
}

func argument(x *ast.CallExpr, f *function, param types.Object) ast.Expr {
	for i, p := range f.params {
		if p == param && i < len(x.Args) && (!f.last || i < len(f.params)-1) {
			return x.Args[i]
		}
	}
	return nil
}

func distinct(pieces []piece) []piece {
	var out []piece
	seen := map[piece]bool{}
	for _, p := range pieces {
		if p.known && p.text == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func (t *tracer) names(e ast.Expr, seen map[ast.Expr]bool) *given {
	out := &given{names: map[string]bool{}}
	if e == nil {
		return out
	}
	if seen[e] {
		return out
	}
	seen[e] = true
	add := func(other *given) {
		for name := range other.names {
			out.names[name] = true
		}
		out.open = out.open || other.open
		out.loose = out.loose || other.loose
		out.params = append(out.params, other.params...)
	}
	unknown := func() *given { out.open = true; return out }
	s := t.inside[e]
	if s != nil && s.info.Types[e].IsNil() {
		return out
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		if key := field(s, x, "Key"); key != nil {
			got, err := t.trace(key)
			if err != nil || len(got) != 1 {
				return unknown()
			}
			if !got[0].known {
				out.params = append(out.params, got[0].param)
				return out
			}
			out.names[got[0].text] = true
			return out
		}
		for _, elt := range x.Elts {
			add(t.names(elt, seen))
		}
		return out
	case *ast.CallExpr:
		if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "append" && s != nil && s.info.Uses[id] == types.Universe.Lookup("append") {
			out.loose = true
			for _, arg := range x.Args {
				add(t.names(arg, seen))
			}
			return out
		}
		f := t.functions[t.object(x.Fun)]
		if f == nil || f.body == nil || len(f.body.List) != 1 {
			return unknown()
		}
		r, ok := f.body.List[0].(*ast.ReturnStmt)
		if !ok || len(r.Results) != 1 {
			return unknown()
		}
		inner := t.names(r.Results[0], map[ast.Expr]bool{})
		add(&given{names: inner.names, open: inner.open, loose: inner.loose})
		for _, p := range inner.params {
			arg := argument(x, f, p)
			if arg == nil {
				return unknown()
			}
			got, err := t.trace(arg)
			if err != nil || len(got) != 1 || !got[0].known {
				return unknown()
			}
			out.names[got[0].text] = true
		}
		return out
	case *ast.Ident, *ast.SelectorExpr:
		o := t.object(x.(ast.Expr))
		if o == nil {
			return unknown()
		}
		if t.owner[o] != nil {
			if len(t.values[o]) > 0 {
				return unknown()
			}
			out.params = append(out.params, o)
			return out
		}
		if len(t.values[o]) == 0 {
			return unknown()
		}
		out.loose = out.loose || len(t.values[o]) > 1
		for _, a := range t.values[o] {
			if a.index >= 0 || a.each {
				return unknown()
			}
			add(t.names(a.expr, seen))
		}
		return out
	}
	return unknown()
}

func field(s *source, x *ast.CompositeLit, name string) ast.Expr {
	if s == nil {
		return nil
	}
	st, ok := under(s.info.Types[x].Type).(*types.Struct)
	if !ok {
		return nil
	}
	for i, e := range x.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == name {
				return kv.Value
			}
		} else if st.Field(i).Name() == name {
			return e
		}
	}
	return nil
}

func (t *tracer) settle(k sink) {
	k.id, k.context, k.plural = distinct(k.id), distinct(k.context), distinct(k.plural)
	var owner *function
	for _, group := range [][]piece{k.id, k.context, k.plural} {
		for _, p := range group {
			if !p.known && owner == nil {
				owner = t.owner[p.param]
			}
		}
	}
	if owner == nil && k.given != nil && len(k.given.params) > 0 {
		owner = t.owner[k.given.params[0]]
	}
	if owner != nil {
		t.lift(k, owner)
		return
	}
	if len(k.id) == 0 {
		t.fail(k.at, "%sthe text is empty", k.helper)
		return
	}
	if len(k.context) > 1 || (k.hasForm && (len(k.id) != 1 || len(k.plural) != 1)) {
		t.fail(k.at, "%sone text and its plural or context must be given together, as constants", k.helper)
		return
	}
	for _, id := range k.id {
		m := message{Msgid: id.text, Location: t.where(k.at)}
		if len(k.context) == 1 {
			m.Context = &k.context[0].text
		}
		if k.hasForm {
			m.Plural = &k.plural[0].text
		}
		if why := placeholders(m, k.given); why != "" {
			t.fail(k.at, "%q %s", m.Msgid, why)
			continue
		}
		t.messages = append(t.messages, m)
	}
}

func (t *tracer) lift(k sink, f *function) {
	if f.object == nil {
		t.fail(k.at, "a text comes from a parameter of a function without a name, give it a name")
		return
	}
	targets := append([]types.Object{f.object}, t.holders[f.object]...)
	if f.recv != nil {
		for _, m := range t.abstract {
			i, ok := m.Type().(*types.Signature).Recv().Type().Underlying().(*types.Interface)
			if ok && m.Name() == f.object.Name() && (types.Implements(f.recv, i) || types.Implements(types.NewPointer(f.recv), i)) {
				targets = append(targets, m)
			}
		}
	}
	if len(t.asValue[f.object]) > len(t.holders[f.object]) {
		t.fail(t.asValue[f.object][0], "%s takes a text, so it must be called by its name", f.object.Name())
		return
	}
	found := 0
	for _, target := range targets {
		for _, c := range t.calls[target] {
			found++
			t.at(k, f, c)
		}
	}
	if found == 0 {
		t.fail(k.at, "nobody calls %s, so its texts are not known", f.object.Name())
	}
}

func (t *tracer) at(k sink, f *function, c call) {
	next := sink{at: c.expr.Pos(), helper: f.object.Name() + ": ", hasForm: k.hasForm}
	swap := func(group []piece) ([]piece, bool) {
		var out []piece
		for _, p := range group {
			if p.known || t.owner[p.param] != f {
				out = append(out, p)
				continue
			}
			arg := argument(c.expr, f, p.param)
			if arg == nil {
				t.fail(c.expr.Pos(), "%s: the text is not a constant", f.object.Name())
				return nil, false
			}
			if t.skipped(arg) {
				return nil, false
			}
			got, err := t.trace(arg)
			if err != nil {
				t.refused(arg, f.object.Name()+": ", err)
				return nil, false
			}
			out = append(out, got...)
		}
		return out, true
	}
	var ok [3]bool
	next.id, ok[0] = swap(k.id)
	next.context, ok[1] = swap(k.context)
	next.plural, ok[2] = swap(k.plural)
	if !ok[0] || !ok[1] || !ok[2] {
		return
	}
	if len(distinct(next.id)) == 0 {
		return
	}
	if k.given != nil {
		next.given = &given{names: map[string]bool{}, open: k.given.open, loose: k.given.loose}
		for name := range k.given.names {
			next.given.names[name] = true
		}
		add := func(g *given) {
			for name := range g.names {
				next.given.names[name] = true
			}
			next.given.open = next.given.open || g.open
			next.given.loose = next.given.loose || g.loose
			next.given.params = append(next.given.params, g.params...)
		}
		for _, p := range k.given.params {
			if t.owner[p] != f {
				next.given.params = append(next.given.params, p)
				continue
			}
			for i, own := range f.params {
				if own != p {
					continue
				}
				rest := c.expr.Args[min(i, len(c.expr.Args)):]
				if !f.last || i < len(f.params)-1 {
					rest = rest[:min(1, len(rest))]
					if _, isText := own.Type().Underlying().(*types.Basic); isText {
						if got, err := t.trace(rest[0]); err == nil && len(got) == 1 && got[0].known {
							next.given.names[got[0].text] = true
						} else {
							next.given.open = true
						}
						continue
					}
				}
				for _, arg := range rest {
					add(t.names(arg, map[ast.Expr]bool{}))
				}
			}
		}
	}
	t.settle(next)
}

func (t *tracer) enclosing(at token.Pos) string {
	for _, f := range t.functions {
		if f.lit == nil && f.body != nil && f.body.Pos() <= at && at < f.body.End() {
			return f.name
		}
	}
	return ""
}

func (t *tracer) skipped(e ast.Expr) bool {
	name := t.enclosing(e.Pos())
	if _, ok := t.allowed[name]; !ok {
		return false
	}
	if got, err := t.trace(e); err == nil && len(got) > 0 {
		return false
	}
	t.used[name] = true
	return true
}

func (t *tracer) refused(e ast.Expr, helper string, err error) {
	at := e.Pos()
	if u, ok := err.(untraced); ok && t.where(u.at) != t.where(at) {
		t.fail(at, "%s%s (%s)", helper, u.why, t.where(u.at))
		return
	}
	t.fail(at, "%s%s", helper, err)
}

func (t *tracer) start(at token.Pos, id, context, plural ast.Expr, g *given) {
	k := sink{at: at, hasForm: plural != nil, given: g}
	for _, part := range []struct {
		from ast.Expr
		to   *[]piece
	}{{id, &k.id}, {context, &k.context}, {plural, &k.plural}} {
		if part.from == nil {
			continue
		}
		if t.skipped(part.from) {
			return
		}
		got, err := t.trace(part.from)
		if err != nil {
			t.refused(part.from, "", err)
			return
		}
		*part.to = got
	}
	t.settle(k)
}

func isI18n(p *types.Package) bool { return p != nil && strings.HasSuffix(p.Path(), "/"+i18nPath) }

func isSpec(typ types.Type) bool {
	if typ == nil {
		return false
	}
	if p, ok := typ.Underlying().(*types.Pointer); ok {
		typ = p.Elem()
	}
	named, ok := typ.(*types.Named)
	return ok && named.Obj().Name() == "Spec" && isI18n(named.Obj().Pkg())
}

var textMethods = map[string][3]int{"Gettext": {0, -1, -1}, "PGettext": {1, 0, -1}, "NGettext": {0, -1, 1}, "NPGettext": {1, 0, 2}}

func (t *tracer) textMethod(o types.Object) (at [3]int, ok bool) {
	fn, isFunc := o.(*types.Func)
	if !isFunc {
		return at, false
	}
	recv := fn.Type().(*types.Signature).Recv()
	if at, ok = textMethods[fn.Name()]; !ok || recv == nil {
		return at, false
	}
	if named, isNamed := recv.Type().(*types.Pointer); isNamed && isI18n(fn.Pkg()) {
		if n, _ := named.Elem().(*types.Named); n != nil && n.Obj().Name() == "Catalogs" {
			return [3]int{1, -1, -1}, true
		}
	}
	return at, true
}

func (t *tracer) run() {
	for _, s := range t.packages {
		if s.path == i18nPath || strings.HasPrefix(s.path, i18nPath+"/") {
			continue
		}
		for _, file := range s.files {
			ast.Inspect(file, func(n ast.Node) bool {
				t.look(s, n)
				return true
			})
		}
	}
	for o, places := range t.asValue {
		if _, ok := t.textMethod(o); ok {
			for _, at := range places {
				t.fail(at, "%s must be called, not passed on", o.Name())
			}
		}
	}
	for name, why := range t.allowed {
		if !t.used[name] {
			t.errors[fmt.Sprintf("%s: is listed as an exception (%s) but does not need one", name, why)] = true
		}
	}
}

func (t *tracer) look(s *source, n ast.Node) {
	switch x := n.(type) {
	case *ast.CompositeLit:
		if !isSpec(s.info.Types[x].Type) {
			return
		}
		id := field(s, x, "ID")
		if id == nil {
			t.fail(x.Pos(), "a Spec without its ID")
			return
		}
		t.start(x.Pos(), id, field(s, x, "Ctx"), field(s, x, "Plural"), t.names(field(s, x, "Params"), map[ast.Expr]bool{}))
	case *ast.AssignStmt:
		for _, left := range x.Lhs {
			sel, ok := left.(*ast.SelectorExpr)
			if !ok || !isSpec(s.info.Types[sel.X].Type) || (sel.Sel.Name != "ID" && sel.Sel.Name != "Ctx" && sel.Sel.Name != "Plural") {
				continue
			}
			if name := t.enclosing(x.Pos()); t.allowed[name] != "" {
				t.used[name] = true
				continue
			}
			t.fail(x.Pos(), "the %s of a Spec is set in its literal", sel.Sel.Name)
		}
	case *ast.CallExpr:
		if o := t.object(x.Fun); o != nil {
			if at, ok := t.textMethod(o); ok {
				part := func(i int) ast.Expr {
					if at[i] < 0 {
						return nil
					}
					return x.Args[at[i]]
				}
				t.start(x.Pos(), part(0), part(1), part(2), nil)
			}
			if o.Pkg() != nil && o.Pkg().Path() == "fmt" && strings.HasSuffix(o.Name(), "f") {
				for _, arg := range x.Args {
					if inner, ok := ast.Unparen(arg).(*ast.CallExpr); ok {
						if _, text := t.textMethod(t.object(inner.Fun)); text {
							t.formatted(s, x, arg)
						}
					}
				}
			}
		}
	}
}

func (t *tracer) formatted(s *source, x *ast.CallExpr, arg ast.Expr) {
	sig, ok := s.info.Types[x.Fun].Type.(*types.Signature)
	if ok && sig.Variadic() && sig.Params().Len() >= 2 && len(x.Args) > sig.Params().Len()-2 && x.Args[sig.Params().Len()-2] == arg {
		t.fail(arg.Pos(), "a translated text is used as a format, use a Spec with Params")
	}
}

var placeholder = regexp.MustCompile(`%(?:\((\w*)\))?([#0\- +]*\d*(?:\.\d+)?)([a-zA-Z%])?`)

func placeholders(m message, g *given) string {
	texts := []string{m.Msgid}
	if m.Plural != nil {
		texts = append(texts, *m.Plural)
	}
	wanted := map[string]bool{}
	for _, text := range texts {
		for _, p := range placeholder.FindAllStringSubmatch(text, -1) {
			switch {
			case p[1] != "" && p[3] != "" && strings.Contains("sdifg", p[3]):
				wanted[p[1]] = true
			case g != nil && (g.open || len(g.names) > 0 || m.Plural != nil) && p[0] != "%%":
				return "has a % that is not a named placeholder such as %(name)s"
			}
		}
	}
	if g == nil {
		if len(wanted) > 0 {
			return "has placeholders, so it needs a Spec with Params"
		}
		return ""
	}
	if g.open {
		return ""
	}
	have := map[string]bool{}
	for name := range g.names {
		have[name] = true
	}
	if m.Plural != nil {
		have["num"] = true
	}
	var missing, unused []string
	for name := range wanted {
		if !have[name] {
			missing = append(missing, "%("+name+")s")
		}
	}
	for name := range g.names {
		if !wanted[name] && !g.loose && !(name == "num" && m.Plural != nil) {
			unused = append(unused, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unused)
	if len(missing) > 0 {
		return "has no value for " + strings.Join(missing, ", ")
	}
	if len(unused) > 0 {
		return "gets " + strings.Join(unused, ", ") + " but has no such placeholder"
	}
	return ""
}
