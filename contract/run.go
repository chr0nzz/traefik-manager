package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Result struct {
	Name     string            `json:"name"`
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	As       string            `json:"as"`
	Status   int               `json:"status"`
	Type     string            `json:"type,omitempty"`
	Location string            `json:"location,omitempty"`
	JSON     any               `json:"json,omitempty"`
	Text     string            `json:"text,omitempty"`
	Files    map[string]string `json:"files,omitempty"`
	raw      []byte
	header   http.Header
}

func (e *Env) vars() map[string]string {
	v := map[string]string{
		"CONFIG": filepath.Join(e.Dir, "config"),
		"LOGS":   filepath.Join(e.Dir, "logs"),
		"STUB":   e.stub.URL(),
	}
	for k, x := range e.caught {
		v[k] = x
	}
	if e.csrf != "" {
		v["CSRF"] = e.csrf
	}
	return v
}

func (e *Env) expand(s string) string {
	for k, v := range e.vars() {
		s = strings.ReplaceAll(s, "{{"+k+"}}", v)
	}
	return expandTOTP(s, time.Now())
}

func (e *Env) expandAny(v any) any {
	switch t := v.(type) {
	case string:
		return e.expand(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = e.expandAny(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = e.expandAny(x)
		}
		return out
	}
	return v
}

func (e *Env) writeFiles(c *Case) error {
	if len(c.Write) == 0 {
		return nil
	}
	root, err := os.OpenRoot(e.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, content := range c.Write {
		clean := filepath.Clean(filepath.FromSlash(name))
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("case %s: write path %q leaves the temp folder", c.Name, name)
		}
		if content == nil {
			if err := root.Remove(clean); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("case %s: write path %q: %w", c.Name, name, err)
			}
			continue
		}
		if err := root.WriteFile(clean, []byte(e.expand(*content)), 0o644); err != nil {
			return fmt.Errorf("case %s: write path %q: %w", c.Name, name, err)
		}
	}
	return nil
}

func (e *Env) do(c *Case) (*Result, error) {
	if err := e.writeFiles(c); err != nil {
		return nil, err
	}
	var body io.Reader
	ctype := ""
	method := strings.ToUpper(c.Method)
	write := method != http.MethodGet && method != http.MethodHead
	useCSRF := c.As == "session" && write && (c.CSRF == nil || *c.CSRF)
	switch {
	case c.JSON != nil:
		data, err := json.Marshal(e.expandAny(c.JSON))
		if err != nil {
			return nil, err
		}
		body, ctype = bytes.NewReader(data), "application/json"
	case c.Form != nil:
		f := url.Values{}
		for k, v := range c.Form {
			f.Set(k, e.expand(v))
		}
		if useCSRF && f.Get("csrf_token") == "" {
			f.Set("csrf_token", e.csrf)
		}
		body, ctype = strings.NewReader(f.Encode()), "application/x-www-form-urlencoded"
	case c.Raw != "":
		body, ctype = strings.NewReader(e.expand(c.Raw)), "text/plain"
	}
	req, err := http.NewRequest(method, e.Base+e.expand(c.Path), body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("Accept-Language", "en")
	if strings.HasPrefix(c.Path, "/api/") {
		req.Header.Set("X-Requested-With", "fetch")
	}
	if useCSRF {
		req.Header.Set("X-CSRF-Token", e.csrf)
	}
	for k, v := range c.Headers {
		req.Header.Set(k, e.expand(v))
	}
	client := e.session
	switch c.As {
	case "apikey":
		client = e.anon
		req.Header.Set("X-Api-Key", contractAPIKey)
	case "badkey":
		client = e.anon
		req.Header.Set("X-Api-Key", "tm_wrong_key")
	case "anon":
		client = e.anon
	case "guest":
		client = e.guest
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if len(c.Capture) > 0 {
		if err := e.capture(c, data, resp.Header.Get("Location")); err != nil {
			return nil, err
		}
	}
	r := &Result{Name: c.Name, Method: method, Path: c.Path, As: c.As, Status: resp.StatusCode, raw: data, header: resp.Header}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	r.Type = mt
	if loc := resp.Header.Get("Location"); loc != "" {
		r.Location = e.normalizeString(loc)
	}
	mode := c.Body
	if mode == "" {
		switch {
		case mt == "application/json":
			mode = "json"
		case mt == "text/html":
			mode = "skip"
		default:
			mode = "text"
		}
	}
	switch mode {
	case "json":
		var v any
		if len(data) > 0 {
			if err := json.Unmarshal(data, &v); err != nil {
				r.Text = "invalid json: " + e.normalizeString(string(data))
				break
			}
			r.JSON = sortUnordered(e.normalize(v, c.Ignore, "$"), c.Unorder, "$")
		}
	case "text":
		r.Text = e.normalizeString(string(data))
	}
	if len(c.Files) > 0 {
		r.Files = map[string]string{}
		for _, f := range c.Files {
			p := filepath.Join(e.Dir, filepath.FromSlash(f))
			b, err := os.ReadFile(p)
			if err != nil {
				r.Files[f] = "<missing>"
				continue
			}
			r.Files[f] = e.normalizeString(string(b))
		}
	}
	return r, nil
}

var volatileKeys = map[string]bool{"csrf_token": true}

func (e *Env) normalizeString(s string) string {
	s = strings.ReplaceAll(s, e.Dir, "{{TMP}}")
	if real, err := filepath.EvalSymlinks(e.Dir); err == nil && real != e.Dir {
		s = strings.ReplaceAll(s, real, "{{TMP}}")
	}
	for addr, name := range map[string]string{
		e.stub.Addr:                         "{{STUB}}",
		"127.0.0.1:" + strconv.Itoa(e.Port): "{{TARGET}}",
		"localhost:" + strconv.Itoa(e.Port): "{{TARGET}}",
	} {
		s = strings.ReplaceAll(s, addr, name)
		s = strings.ReplaceAll(s, url.QueryEscape(addr), name)
	}
	if e.csrf != "" {
		s = strings.ReplaceAll(s, e.csrf, "{{CSRF}}")
	}
	names := make([]string, 0, len(e.caught))
	for k, v := range e.caught {
		if len(v) >= 4 {
			names = append(names, k)
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return len(e.caught[names[i]]) > len(e.caught[names[j]])
	})
	for _, k := range names {
		s = strings.ReplaceAll(s, e.caught[k], "{{"+k+"}}")
	}
	return s
}

func (e *Env) normalize(v any, ignore []string, at string) any {
	for _, ig := range ignore {
		if matchJSONPath(ig, at) {
			return "{{IGNORED}}"
		}
	}
	switch t := v.(type) {
	case string:
		return e.normalizeString(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			if volatileKeys[k] {
				out[k] = "{{IGNORED}}"
				continue
			}
			out[k] = e.normalize(x, ignore, at+"."+k)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = e.normalize(x, ignore, at+"["+strconv.Itoa(i)+"]")
		}
		return out
	}
	return v
}

var indexRe = regexp.MustCompile(`\[\d+\]`)

func matchJSONPath(pattern, at string) bool {
	if pattern == at {
		return true
	}
	if strings.Contains(pattern, "[*]") {
		return strings.ReplaceAll(pattern, "[*]", "[]") == indexRe.ReplaceAllString(at, "[]")
	}
	if strings.HasPrefix(pattern, "..") {
		return strings.HasSuffix(at, pattern[1:])
	}
	return false
}

func diffResults(want, got *Result) []string {
	var out []string
	if want.Status != got.Status {
		out = append(out, fmt.Sprintf("status: want %d, got %d", want.Status, got.Status))
	}
	if want.Type != got.Type {
		out = append(out, fmt.Sprintf("content type: want %q, got %q", want.Type, got.Type))
	}
	if want.Location != got.Location {
		out = append(out, fmt.Sprintf("location: want %q, got %q", want.Location, got.Location))
	}
	if want.Text != got.Text {
		out = append(out, fmt.Sprintf("text: want %q, got %q", clip(want.Text), clip(got.Text)))
	}
	out = append(out, diffJSON("$", want.JSON, got.JSON)...)
	keys := map[string]bool{}
	for k := range want.Files {
		keys[k] = true
	}
	for k := range got.Files {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if want.Files[k] != got.Files[k] {
			out = append(out, fmt.Sprintf("file %s differs:\n%s", k, lineDiff(want.Files[k], got.Files[k])))
		}
	}
	return out
}

func clip(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

func diffJSON(at string, want, got any) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want object, got %s", at, short(got))}
		}
		var out []string
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		names := make([]string, 0, len(keys))
		for k := range keys {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			wv, wok := w[k]
			gv, gok := g[k]
			switch {
			case !gok:
				out = append(out, fmt.Sprintf("%s.%s: missing", at, k))
			case !wok:
				out = append(out, fmt.Sprintf("%s.%s: unexpected %s", at, k, short(gv)))
			default:
				out = append(out, diffJSON(at+"."+k, wv, gv)...)
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want array, got %s", at, short(got))}
		}
		if len(w) != len(g) {
			return []string{fmt.Sprintf("%s: want %d items, got %d", at, len(w), len(g))}
		}
		var out []string
		for i := range w {
			out = append(out, diffJSON(fmt.Sprintf("%s[%d]", at, i), w[i], g[i])...)
		}
		return out
	default:
		wj, _ := json.Marshal(want)
		gj, _ := json.Marshal(got)
		if !bytes.Equal(wj, gj) {
			return []string{fmt.Sprintf("%s: want %s, got %s", at, clip(string(wj)), clip(string(gj)))}
		}
	}
	return nil
}

func short(v any) string {
	b, _ := json.Marshal(v)
	return clip(string(b))
}

func lineDiff(a, b string) string {
	al := strings.Split(a, "\n")
	bl := strings.Split(b, "\n")
	var out []string
	n := len(al)
	if len(bl) > n {
		n = len(bl)
	}
	for i := 0; i < n; i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			out = append(out, fmt.Sprintf("  line %d: want %q, got %q", i+1, x, y))
			if len(out) >= 10 {
				out = append(out, "  ...")
				break
			}
		}
	}
	return strings.Join(out, "\n")
}

func sortUnordered(v any, paths []string, at string) any {
	if len(paths) == 0 {
		return v
	}
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = sortUnordered(x, paths, at+"."+k)
		}
	case []any:
		for i, x := range t {
			t[i] = sortUnordered(x, paths, at+"["+strconv.Itoa(i)+"]")
		}
		for _, p := range paths {
			if matchJSONPath(p, at) {
				sort.SliceStable(t, func(i, j int) bool {
					a, _ := json.Marshal(t[i])
					b, _ := json.Marshal(t[j])
					return string(a) < string(b)
				})
				break
			}
		}
	}
	return v
}
