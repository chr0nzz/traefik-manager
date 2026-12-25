package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Spec struct {
	doc   map[string]any
	paths []specPath
}

type specPath struct {
	raw string
	re  *regexp.Regexp
	ops map[string]any
}

var paramRe = regexp.MustCompile(`\{([^}]+)\}`)

func loadSpec(path string) (*Spec, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	s := &Spec{doc: doc}
	paths, _ := doc["paths"].(map[string]any)
	for raw, v := range paths {
		ops, _ := v.(map[string]any)
		s.paths = append(s.paths, specPath{raw: raw, re: regexp.MustCompile("^" + unquoteParams(raw) + "$"), ops: ops})
	}
	sort.Slice(s.paths, func(i, j int) bool {
		return strings.Count(s.paths[i].raw, "{") < strings.Count(s.paths[j].raw, "{")
	})
	return s, nil
}

func unquoteParams(raw string) string {
	var b strings.Builder
	last := 0
	for _, m := range paramRe.FindAllStringSubmatchIndex(raw, -1) {
		b.WriteString(regexp.QuoteMeta(raw[last:m[0]]))
		name := raw[m[2]:m[3]]
		if name == "path" {
			b.WriteString(`.+`)
		} else {
			b.WriteString(`[^/]+`)
		}
		last = m[1]
	}
	b.WriteString(regexp.QuoteMeta(raw[last:]))
	return b.String()
}

func (s *Spec) operation(method, path string) (string, map[string]any) {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	for _, p := range s.paths {
		if !p.re.MatchString(path) {
			continue
		}
		if op, ok := p.ops[strings.ToLower(method)].(map[string]any); ok {
			return p.raw, op
		}
	}
	return "", nil
}

func (s *Spec) resolve(v any) any {
	for i := 0; i < 20; i++ {
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		ref, ok := m["$ref"].(string)
		if !ok {
			return v
		}
		v = s.lookup(ref)
	}
	return v
}

func (s *Spec) lookup(ref string) any {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	var cur any = s.doc
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

type Issue struct {
	Kind   string `json:"kind"`
	Msg    string `json:"msg"`
	Ptr    string `json:"ptr,omitempty"`
	Key    string `json:"key,omitempty"`
	At     string `json:"at,omitempty"`
	Status int    `json:"status,omitempty"`
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Value  any    `json:"value,omitempty"`
}

func escPtr(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func (s *Spec) resolvePtr(v any, ptr string) (any, string) {
	for i := 0; i < 20; i++ {
		m, ok := v.(map[string]any)
		if !ok {
			return v, ptr
		}
		ref, ok := m["$ref"].(string)
		if !ok {
			return v, ptr
		}
		v, ptr = s.lookup(ref), ref
	}
	return v, ptr
}

func (s *Spec) responseSchema(op map[string]any, opPtr string, status int) (any, string, string, bool) {
	resps, _ := op["responses"].(map[string]any)
	code := strconv.Itoa(status)
	key := code
	r, ok := resps[code]
	if !ok {
		key = code[:1] + "XX"
		r, ok = resps[key]
	}
	if !ok {
		key = "default"
		r, ok = resps[key]
	}
	if !ok {
		return nil, "", "", false
	}
	rv, rptr := s.resolvePtr(r, opPtr+"/responses/"+key)
	rm, _ := rv.(map[string]any)
	content, _ := rm["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	if media == nil {
		return nil, rptr, "", true
	}
	return media["schema"], rptr, rptr + "/content/application~1json/schema", true
}

func (s *Spec) Check(res *Result, raw any) []string {
	var out []string
	for _, i := range s.Issues(res, raw) {
		out = append(out, i.Msg)
	}
	return out
}

func (s *Spec) Issues(res *Result, raw any) []Issue {
	if res.Type != "application/json" {
		return nil
	}
	sp, op := s.operation(res.Method, res.Path)
	if op == nil {
		return []Issue{{Kind: "noop", Msg: "no operation in openapi.yaml", Method: res.Method, Path: res.Path, Status: res.Status, Value: raw}}
	}
	opPtr := "#/paths/" + escPtr(sp) + "/" + strings.ToLower(res.Method)
	schema, rptr, sptr, found := s.responseSchema(op, opPtr, res.Status)
	if !found {
		return []Issue{{Kind: "status", Msg: fmt.Sprintf("%s %s: status %d not documented", res.Method, sp, res.Status), Ptr: opPtr, Status: res.Status, Value: raw}}
	}
	if schema == nil {
		return []Issue{{Kind: "noschema", Msg: fmt.Sprintf("%s %s: status %d has no JSON schema", res.Method, sp, res.Status), Ptr: rptr, Status: res.Status, Value: raw}}
	}
	return s.validate(schema, sptr, raw, "$")
}

func schemaTypes(m map[string]any) []string {
	switch t := m["type"].(type) {
	case string:
		out := []string{t}
		if n, _ := m["nullable"].(bool); n {
			out = append(out, "null")
		}
		return out
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func jsonType(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case float64:
		if t == float64(int64(t)) {
			return "integer"
		}
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

func typeOK(types []string, v any) bool {
	if len(types) == 0 {
		return true
	}
	jt := jsonType(v)
	for _, t := range types {
		if t == jt || (t == "number" && jt == "integer") {
			return true
		}
	}
	return false
}

func (s *Spec) validate(schema any, ptr string, v any, at string) []Issue {
	rv, ptr := s.resolvePtr(schema, ptr)
	m, _ := rv.(map[string]any)
	if m == nil {
		return nil
	}
	if branches, ok := m["oneOf"].([]any); ok {
		return s.validateAny(branches, m, ptr, "oneOf", v, at)
	}
	if branches, ok := m["anyOf"].([]any); ok {
		return s.validateAny(branches, m, ptr, "anyOf", v, at)
	}
	if parts, ok := m["allOf"].([]any); ok {
		return s.validate(s.mergeAllOf(parts, m, ptr), ptr, v, at)
	}
	types := schemaTypes(m)
	if !typeOK(types, v) {
		return []Issue{{Kind: "type", Msg: fmt.Sprintf("%s: %s, spec says %s", at, jsonType(v), strings.Join(types, "|")), Ptr: ptr, At: at, Value: v}}
	}
	if enum, ok := m["enum"].([]any); ok && v != nil {
		hit := false
		for _, e := range enum {
			if fmt.Sprint(e) == fmt.Sprint(v) {
				hit = true
				break
			}
		}
		if !hit {
			return []Issue{{Kind: "enum", Msg: fmt.Sprintf("%s: %v not in enum", at, v), Ptr: ptr, At: at, Value: v}}
		}
	}
	var out []Issue
	propPtrs, _ := m["x-prop-ptrs"].(map[string]string)
	switch t := v.(type) {
	case map[string]any:
		props, _ := m["properties"].(map[string]any)
		addl, hasAddl := m["additionalProperties"]
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if ps, ok := props[k]; ok {
				pp := ptr + "/properties/" + escPtr(k)
				if q, ok := propPtrs[k]; ok {
					pp = q
				}
				out = append(out, s.validate(ps, pp, t[k], at+"."+k)...)
				continue
			}
			if hasAddl {
				if am, ok := addl.(map[string]any); ok {
					out = append(out, s.validate(am, ptr+"/additionalProperties", t[k], at+"."+k)...)
					continue
				}
				if b, ok := addl.(bool); ok && b {
					continue
				}
			} else if props == nil {
				continue
			}
			out = append(out, Issue{Kind: "field", Msg: fmt.Sprintf("%s.%s: undocumented field", at, k), Ptr: ptr, Key: k, At: at + "." + k, Value: t[k]})
		}
	case []any:
		if items, ok := m["items"]; ok {
			seen := map[string]bool{}
			for i, x := range t {
				for _, issue := range s.validate(items, ptr+"/items", x, fmt.Sprintf("%s[%d]", at, i)) {
					issue.Msg = indexRe.ReplaceAllString(issue.Msg, "[*]")
					issue.At = indexRe.ReplaceAllString(issue.At, "[*]")
					if !seen[issue.Msg] {
						seen[issue.Msg] = true
						out = append(out, issue)
					}
				}
			}
		}
	}
	return out
}

func (s *Spec) mergeAllOf(parts []any, base map[string]any, basePtr string) map[string]any {
	merged := map[string]any{}
	props := map[string]any{}
	ptrs := map[string]string{}
	for k, v := range base {
		if k != "allOf" && k != "x-prop-ptrs" {
			merged[k] = v
		}
	}
	if bp, ok := base["properties"].(map[string]any); ok {
		for k, v := range bp {
			props[k] = v
			ptrs[k] = basePtr + "/properties/" + escPtr(k)
		}
	}
	if bpp, ok := base["x-prop-ptrs"].(map[string]string); ok {
		for k, v := range bpp {
			ptrs[k] = v
		}
	}
	for i, p := range parts {
		pv, pptr := s.resolvePtr(p, basePtr+"/allOf/"+strconv.Itoa(i))
		pm, _ := pv.(map[string]any)
		if inner, ok := pm["allOf"].([]any); ok {
			pm = s.mergeAllOf(inner, pm, pptr)
		}
		innerPtrs, _ := pm["x-prop-ptrs"].(map[string]string)
		for k, v := range pm {
			switch k {
			case "properties":
				for pk, pvv := range v.(map[string]any) {
					props[pk] = pvv
					if q, ok := innerPtrs[pk]; ok {
						ptrs[pk] = q
					} else {
						ptrs[pk] = pptr + "/properties/" + escPtr(pk)
					}
				}
			case "allOf", "x-prop-ptrs":
			default:
				if _, set := merged[k]; !set {
					merged[k] = v
				}
			}
		}
	}
	if len(props) > 0 {
		merged["properties"] = props
	}
	merged["x-prop-ptrs"] = ptrs
	return merged
}

func (s *Spec) validateAny(branches []any, parent map[string]any, parentPtr, kind string, v any, at string) []Issue {
	var best []Issue
	for i, b := range branches {
		bv, bptr := s.resolvePtr(b, parentPtr+"/"+kind+"/"+strconv.Itoa(i))
		bm, _ := bv.(map[string]any)
		if bm == nil {
			continue
		}
		if pp, ok := parent["properties"].(map[string]any); ok {
			bm = s.mergeAllOf([]any{map[string]any{"properties": pp}}, bm, bptr)
			ptrs, _ := bm["x-prop-ptrs"].(map[string]string)
			for k := range pp {
				if _, own := bm["properties"].(map[string]any)[k]; own && ptrs != nil {
					if inBranch, ok := bv.(map[string]any)["properties"].(map[string]any); !ok || inBranch[k] == nil {
						ptrs[k] = parentPtr + "/properties/" + escPtr(k)
					}
				}
			}
		}
		issues := s.validate(bm, bptr, v, at)
		if len(issues) == 0 {
			return nil
		}
		if i == 0 || len(issues) < len(best) {
			best = issues
		}
	}
	return best
}
