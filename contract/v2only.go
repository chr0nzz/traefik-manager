package main

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

const pagePolicy = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: http: https:; font-src 'self' data:; connect-src 'self'; " +
	"worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'"

type V2 struct {
	Why     string            `yaml:"why"`
	Headers map[string]string `yaml:"headers"`
	JSON    map[string]any    `yaml:"json"`
}

func (o *Options) isGo() bool { return filepath.Base(o.Start) == "go.sh" }

func shownAsPage(ctype string) bool {
	switch ctype {
	case "text/html", "text/plain", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml":
		return true
	}
	return false
}

func checkPolicy(r *Result) []string {
	want := ""
	if shownAsPage(r.Type) {
		want = pagePolicy
	}
	if got := r.header.Get("Content-Security-Policy"); got != want {
		return []string{fmt.Sprintf("policy of %q: want %q, got %q", r.Type, want, got)}
	}
	return nil
}

func (v *V2) check(want, got *Result) ([]string, *Result) {
	if v == nil {
		return nil, got
	}
	var out []string
	for _, name := range sortedKeys(v.Headers) {
		if have := strings.Join(got.header.Values(name), ", "); have != v.Headers[name] {
			out = append(out, fmt.Sprintf("header %s: want %q, got %q", name, v.Headers[name], have))
		}
	}
	if len(v.JSON) == 0 {
		return out, got
	}
	obj, ok := got.JSON.(map[string]any)
	if !ok {
		return append(out, "new fields: the answer is not an object"), got
	}
	recorded, _ := want.JSON.(map[string]any)
	rest := *got
	left := map[string]any{}
	for k, x := range obj {
		left[k] = x
	}
	for _, name := range sortedKeys(v.JSON) {
		if have := plain(obj[name]); !reflect.DeepEqual(have, plain(v.JSON[name])) {
			out = append(out, fmt.Sprintf("field %s: want %v, got %v", name, v.JSON[name], have))
		}
		delete(left, name)
		if x, ok := recorded[name]; ok {
			left[name] = x
		}
	}
	rest.JSON = left
	return out, &rest
}

func plain(v any) any {
	switch t := v.(type) {
	case int:
		return float64(t)
	case map[string]any:
		out := map[string]any{}
		for k, x := range t {
			out[k] = plain(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = plain(x)
		}
		return out
	}
	return v
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
