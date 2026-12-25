package routes

import (
	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type RawOutcome int

const (
	RawRefused RawOutcome = iota
	RawNotFound
	RawShown
	RawSaved
)

type refusal struct {
	status int
	code   string
	params map[string]any
	told   *EditResult
}

func refusedWith(code string, params map[string]any) refusal {
	return refusal{status: 409, code: code, params: params}
}

func refuse(code string, params map[string]any) {
	panic(refusal{status: 409, code: code, params: params})
}

func at(file string, line int) map[string]any {
	return map[string]any{"file": file, "line": int64(max(line, 1))}
}

func named(name, file string, line int) map[string]any {
	m := at(file, line)
	m["name"] = name
	return m
}

func (r *RawReply) Reason() string {
	if r.Code == "" {
		return ""
	}
	return agenterrors.Render(r.Code, r.Params, i18n.Null)
}

func (e *RawEnv) refused(f refusal) *RawReply {
	return &RawReply{Status: f.status, Outcome: RawRefused, Code: f.code, Params: f.params, Body: map[string]any{
		"ok": false, "error": agenterrors.Render(f.code, f.params, e.T), "code": f.code, "params": f.params}}
}

func (r *RawReply) coded(code string, params map[string]any) *RawReply {
	r.Outcome, r.Code, r.Params = RawRefused, code, params
	return r
}

func (e *RawEnv) notFound(body map[string]any) *RawReply {
	return &RawReply{Status: 404, Outcome: RawNotFound, Code: "route_not_found", Body: body}
}

func caught(f func()) (ref *refusal, why string) {
	defer func() {
		switch v := recover().(type) {
		case nil:
		case refusal:
			ref = &v
		case bail:
			why = v.why
		default:
			panic(v)
		}
	}()
	f()
	return nil, ""
}

func problemRefusal(file string, p *yamlrt.Problem) refusal {
	params := at(file, p.Line)
	code := "raw_file_broken"
	switch p.Kind {
	case yamlrt.BadCharacter:
		code = "raw_characters"
	case yamlrt.SplitTemplate:
		code = "raw_template_lines"
	case yamlrt.SecondDocument:
		code = "raw_documents"
	case yamlrt.RepeatedKey:
		code = "raw_duplicate_key"
		params["name"], params["first"] = p.Name, int64(p.First)
	case yamlrt.TooLarge:
		code, params = "raw_too_large", map[string]any{"file": file}
	default:
		params["detail"] = p.Detail
	}
	return refusal{status: 409, code: code, params: params}
}
