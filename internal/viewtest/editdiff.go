package viewtest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type outcome struct {
	status int
	body   string
	files  map[string]string
	rows   string
	kept   string
	reads  int
}

func backupNames(tree map[string]string) string {
	var names []string
	for name := range tree {
		if strings.HasPrefix(name, "backups/") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func configFiles(tree map[string]string) map[string]string {
	out := map[string]string{}
	for name, text := range tree {
		if strings.HasSuffix(name, "/") || strings.HasPrefix(name, "backups/") || name == "agents.yml" || strings.HasPrefix(name, "notifications.yml") || strings.HasSuffix(name, ".before-json") {
			continue
		}
		out[name] = text
	}
	return out
}

func postedFiles(sent []SentSpec) map[string]string {
	out := map[string]string{}
	for _, s := range onlyPosts(sent) {
		var in struct{ Name, Content string }
		if s.Body != nil && json.Unmarshal([]byte(*s.Body), &in) == nil {
			out["agent:"+in.Name] = "0:" + in.Content
		}
	}
	return out
}

func listedFiles(c Case) map[string]string {
	out := map[string]string{}
	for call, answer := range c.Outbound {
		if !strings.HasPrefix(call, "GET ") || !strings.HasSuffix(call, "/api/configs") {
			continue
		}
		var in struct {
			Files []struct{ Name, Content string }
		}
		if json.Unmarshal([]byte(answer.Body), &in) == nil {
			for _, f := range in.Files {
				out[f.Name] = f.Content
			}
		}
	}
	return out
}

func outcomes(h *harness, w *httptest.ResponseRecorder, c Case) (got, want, before outcome) {
	cfg := func(s string) string { return strings.ReplaceAll(s, h.dir, "<CFG>") }
	got = outcome{w.Code, cfg(w.Body.String()), configFiles(Snapshot(h.dir)), "", backupNames(Snapshot(h.dir)), len(h.out.sent) - len(onlyPosts(h.out.sent))}
	want = outcome{c.Status, c.RespBody, configFiles(c.AfterTree), "", backupNames(c.AfterTree), 0}
	before = outcome{0, "", configFiles(h.before), "", backupNames(h.before), 0}
	if c.AfterTree == nil {
		got.files, before.files = map[string]string{}, map[string]string{}
	}
	for k, v := range postedFiles(h.out.sent) {
		got.files[k] = v
	}
	if c.Sent != nil {
		want.reads = len(*c.Sent) - len(onlyPosts(*c.Sent))
		for k, v := range postedFiles(*c.Sent) {
			want.files[k] = v
		}
	}
	if b, err := os.ReadFile(filepath.Join(h.dir, "manager.yml")); err == nil {
		got.rows = strings.ReplaceAll(string(b), h.dir, "<TMP>/config")
	}
	if t := c.Before["manager.yml"]; t != nil {
		before.rows, want.rows = *t, *t
	}
	if t, changed := c.Files["manager.yml"]; changed && t != nil {
		want.rows = *t
	}
	if v1form.Same(got.rows, want.rows) {
		got.rows = want.rows
	}
	listed := listedFiles(c)
	for k, v := range got.files {
		if _, posted := before.files[k]; !posted && strings.HasPrefix(k, "agent:") {
			before.files[k] = "not posted:" + listed[strings.TrimPrefix(k, "agent:")] + v[:0]
		}
	}
	return got, want, before
}

var templates = yamlrt.NewTextHider()

type answered struct {
	Message, Error, Code string
}

func answerOf(body string) (a answered) {
	json.Unmarshal([]byte(body), &a)
	return a
}

type valueDiff struct {
	path      []string
	got, want any
}

func diffValues(got, want any, path []string, out *[]valueDiff) {
	g, ok1 := got.(yamlrt.Map)
	w, ok2 := want.(yamlrt.Map)
	if len(path) < 3 && ok1 != ok2 && (got == nil || want == nil) {
		ok1, ok2 = true, true
	}
	if !ok1 || !ok2 {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			*out = append(*out, valueDiff{path, got, want})
		}
		return
	}
	names := map[string]bool{}
	for _, it := range g {
		names[it.Key] = true
	}
	for _, it := range w {
		names[it.Key] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		gv, _ := g.Get(n)
		wv, _ := w.Get(n)
		diffValues(gv, wv, append(path[:len(path):len(path)], n), out)
	}
}

func valuesOf(text string) (any, bool) {
	c, err := ownfile.ParseConfig(templates.Hide(v1form.YAML(text)), 1<<20)
	return c.Value, err == nil
}

var formPart = regexp.MustCompile(`name="(serviceName|originalId|middlewareName|originalMwId|isEdit)"\r\n\r\n([^\r]*)\r\n`)

type edited struct {
	names map[string]bool
	edit  bool
	found bool
	gone  bool
	on    bool
	proto string
}

var protoPart = regexp.MustCompile(`name="protocol"\r?\n\r?\n([a-z]+)`)

func editedBy(c Case) edited {
	e := edited{names: map[string]bool{}, gone: strings.HasPrefix(c.Path, "/delete/") || strings.HasSuffix(c.Path, "/toggle"),
		on: strings.HasSuffix(c.Path, "/toggle") && c.Body != nil && strings.Contains(*c.Body, `"enable": true`)}
	add := func(name string) {
		if i := strings.LastIndex(name, "::"); i >= 0 {
			name = name[i+2:]
		}
		if name != "" {
			e.names[name], e.names[name+"-service"], e.names[name+"-transport"], e.names[name+"-headers"] = true, true, true, true
		}
	}
	if c.Body != nil {
		if form, err := url.ParseQuery(*c.Body); err == nil {
			for _, k := range []string{"serviceName", "originalId", "middlewareName", "originalMwId"} {
				add(form.Get(k))
			}
			e.edit = form.Get("isEdit") == "true"
			e.proto = form.Get("protocol")
		}
		if m := protoPart.FindStringSubmatch(*c.Body); m != nil {
			e.proto = m[1]
		}
		var in struct{ Name, OriginalName string }
		if json.Unmarshal([]byte(*c.Body), &in) == nil {
			add(in.Name)
			add(in.OriginalName)
		}
	}
	if c.Body != nil {
		for _, m := range formPart.FindAllStringSubmatch(*c.Body, -1) {
			if m[1] == "isEdit" {
				e.edit = m[2] == "true"
			} else {
				add(m[2])
			}
		}
	}
	if u, err := url.PathUnescape(c.Path); err == nil {
		for _, part := range strings.Split(u, "/") {
			add(part)
		}
	}
	return e
}

func at(v any, path []string) any {
	for _, k := range path {
		m, _ := v.(yamlrt.Map)
		v, _ = m.Get(k)
	}
	return v
}

func oneSpace(v any) string {
	return strings.NewReplacer("\\x85", " ", "\u0085", " ", "\u2028", " ", "\u2029", " ", "\r", " ", "\n", " ").Replace(fmt.Sprint(v))
}

func westernDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x660 && r <= 0x669 {
			return '0' + r - 0x660
		}
		return r
	}, s)
}

func plainNumber(name string) bool {
	return yamlrt.ResolvePlain(name) != "!!str"
}

func whyFile(name, got, want, before string, by edited, add func(string)) string {
	if got == want {
		return ""
	}
	if strings.HasPrefix(before, "link:") {
		return ""
	}
	if got == "" || want == "" {
		return "file only on one side: " + name
	}
	_, gt, _ := strings.Cut(got, ":")
	_, wt, _ := strings.Cut(want, ":")
	gv, ok := valuesOf(gt)
	if !ok {
		return "Go wrote a file nobody can read: " + name
	}
	wv, ok := valuesOf(wt)
	if !ok {
		add("the recorded file cannot be compared")
		return ""
	}
	var diffs []valueDiff
	diffValues(gv, wv, nil, &diffs)
	if len(diffs) == 0 {
		if gt == wt {
			add("the rights of the file stay")
		} else {
			add("layout of the file, same values")
		}
		return ""
	}
	_, bt, _ := strings.Cut(before, ":")
	bv, _ := valuesOf(bt)
	for _, d := range diffs {
		if why := whyValue(d, at(bv, d.path), by); why != "" {
			add(why)
			continue
		}
		return fmt.Sprintf("%s: %s: got %.80v, v1 %.80v", name, strings.Join(d.path, "."), d.got, d.want)
	}
	return ""
}

func emptyMap(v any) bool {
	m, ok := v.(yamlrt.Map)
	for _, it := range m {
		if !emptyMap(it.Value) {
			return false
		}
	}
	return v == nil || ok
}

func sameRows(a, b string) bool {
	av, _ := valuesOf(a)
	bv, _ := valuesOf(b)
	for _, key := range []string{"disabled_routes", "managed_middlewares"} {
		x, y := at(av, []string{key}), at(bv, []string{key})
		if !(emptyMap(x) && emptyMap(y)) && fmt.Sprint(x) != fmt.Sprint(y) {
			return false
		}
	}
	return true
}

func oneAgentFile(got, want map[string]string) string {
	mine := ""
	for name := range got {
		if strings.HasPrefix(name, "agent:") {
			if mine != "" || name == "agent:dynamic.yml" {
				return ""
			}
			mine = name
		}
	}
	for name := range want {
		if strings.HasPrefix(name, "agent:") && name != "agent:dynamic.yml" && name != mine {
			return ""
		}
	}
	if want[mine] != "" && want["agent:dynamic.yml"] == "" {
		return ""
	}
	return mine
}

func whyValue(d valueDiff, was any, by edited) string {
	last := ""
	if len(d.path) > 0 {
		last = d.path[len(d.path)-1]
	}
	switch {
	case last == "entryPoints" && fmt.Sprint(d.got) == "[websecure]" || last == "entry_point" && d.got == "websecure":
		return "an entry point whose name is not text is not used"
	case d.want != nil && fmt.Sprint(d.got) == westernDigits(fmt.Sprint(d.want)):
		return "digits of another script are written as 0 to 9"
	case len(d.path) > 0 && !strings.Contains(" http tcp udp tls ", " "+d.path[0]+" ") && fmt.Sprint(d.got) == fmt.Sprint(was):
		return "an entry that was not edited stays as it is"
	case by.edit && by.proto != "" && d.got != nil && d.want == nil && strings.Contains(" http tcp udp ", " "+d.path[0]+" ") && d.path[0] != by.proto && fmt.Sprint(d.got) == fmt.Sprint(was):
		return "a route of another type stays as it is"
	case strings.Contains(fmt.Sprint(d.want), "__TM_TEMPLATE_") && !strings.Contains(fmt.Sprint(d.got), "__TM_TEMPLATE_"):
		return "the template itself, v1 writes a marker"
	case by.found && d.got == nil:
		return notFound
	case len(d.path) > 2 && d.path[1] == "serversTransports" && d.want == nil:
		return "a transport that this route does not own, or that is still used, stays"
	case fmt.Sprint(d.got) == fmt.Sprint(was) && len(d.path) > 2 && !by.names[d.path[2]] && (was != nil || len(d.path) > 3):
		return "an entry that was not edited stays as it is"
	case len(d.path) > 2 && plainNumber(d.path[2]):
		return "a name that is a number is found"
	case d.want != nil && oneSpace(d.got) == oneSpace(d.want):
		return "the characters of the form are kept"
	case strings.Contains(fmt.Sprint(d.got), "@docker") && !strings.Contains(fmt.Sprint(d.want), "@docker"):
		return "a middleware of another provider is left alone"
	case len(d.path) > 3 && d.path[1] == "services" && d.want == nil && by.names[d.path[2]]:
		return "the other settings of a service stay on a rename"
	case len(d.path) > 2 && d.got == nil && by.names[d.path[2]] && (d.path[1] == "options" || d.path[1] == "middlewares"):
		return "the entry moves"
	case by.edit && len(d.path) == 3 && d.want == nil && by.names[d.path[2]] && (d.path[1] == "routers" || d.path[1] == "services"):
		return oneFile
	case len(d.path) == 3 && d.path[1] == "routers" && d.got == nil:
		return notFound
	case len(d.path) == 3 && d.want == nil && strings.Contains(last, "-backend-"):
		return "a -backend- service that this route does not own stays"
	case d.want == nil && len(d.path) == 3 && d.path[1] == "serversTransports", d.want == nil && len(d.path) == 2 && last == "serversTransports":
		return "a transport that this route does not own, or that is still used, stays"
	case by.edit && len(d.path) == 4 && d.path[0] == by.proto && d.path[1] == "routers" && last == "service":
		return "the service comes from the route of the same type"
	case by.edit && len(d.path) > 3 && d.path[1] == "services" && d.got != nil && d.want != nil && fmt.Sprint(d.want) == fmt.Sprint(was):
		return "the new backend is saved, v1 keeps the old one"
	case len(d.path) <= 2 && emptyMap(d.got) && emptyMap(d.want):
		return "an empty section stays"
	case by.gone && len(d.path) == 3 && (d.path[1] == "routers" || d.path[1] == "services") && by.names[d.path[2]] && d.got != nil && d.want == nil && fmt.Sprint(d.got) == fmt.Sprint(was):
		return otherFile
	case by.edit && len(d.path) > 2 && by.names[d.path[2]] && (d.got == nil && was == nil || fmt.Sprint(d.want) == fmt.Sprint(was)):
		return inItsFile
	}
	return ""
}

func whyEditDiffers(got, want, before outcome, by edited) string {
	set := map[string]bool{}
	var reasons []string
	add := func(r string) {
		if !set[r] {
			set[r] = true
			reasons = append(reasons, r)
		}
	}
	ga, wa := answerOf(got.body), answerOf(want.body)
	if got.status == 500 && want.status == 500 && ga == wa && sameRows(got.rows, before.rows) && !sameRows(want.rows, before.rows) {
		return "manager.yml is put back after a failed save"
	}
	if got.status >= 400 {
		for name, text := range got.files {
			if before.files[name] != text {
				return "! refused, but wrote " + name
			}
		}
		if got.rows != before.rows {
			return "! refused, but changed manager.yml"
		}
		if ga.Message == "" && ga.Error == "" {
			return "! refused without a reason"
		}
		switch {
		case want.status < 400:
			if ga.Code == "" {
				return "refused: " + firstOf(ga.Message, ga.Error)
			}
			return "refused: " + ga.Code
		case want.status >= 500:
			return saysWhy
		case want.status != got.status:
			return fmt.Sprintf("%d instead of %d", got.status, want.status)
		case ga == wa && got.kept == before.kept && want.kept != before.kept && !sameRows(want.rows, before.rows):
			return sameRefusal + " and keeps the ledger row of the refused save"
		case ga == wa && got.kept == before.kept && want.kept != before.kept:
			return sameRefusal
		}
		return "own text for the refusal"
	}
	if want.status >= 500 {
		return "v1 answers 500, Go saves"
	}
	if want.status >= 400 {
		return fmt.Sprintf("works, v1 refuses with %d", want.status)
	}
	if strings.HasPrefix(want.body, "[") && got.body != want.body && sameRowsOfText(got.body, want.body) {
		add("layout of the text, same values")
	} else if why := sameTextAnswer(got.body, want.body); why != "" {
		add(why)
	} else if ga != wa {
		return fmt.Sprintf("! other answer: %s, v1 %s", got.body, want.body)
	}
	if off := strings.Contains(got.rows, "disabled_routes") && !strings.Contains(want.rows, "disabled_routes") && got.rows != before.rows; off {
		by.found = true
		add(notFound)
		want.rows = got.rows
	}
	if name := oneAgentFile(got.files, want.files); name != "" {
		add("edits the one file the agent has")
		delete(got.files, name)
		delete(want.files, name)
		delete(want.files, "agent:dynamic.yml")
	}
	names := map[string]bool{}
	for n := range got.files {
		names[n] = true
	}
	for n := range want.files {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		if by.gone && strings.HasPrefix(n, "agent:") && got.files[n] == "" {
			add(otherFile)
			continue
		}
		if by.on && strings.HasPrefix(n, "agent:") && want.files[n] == "" {
			add(foundByName)
			continue
		}
		if bad := whyFile(n, got.files[n], want.files[n], before.files[n], by, add); bad != "" {
			return "! " + bad
		}
	}
	if got.rows != want.rows {
		gv, ok1 := valuesOf(got.rows)
		wv, ok2 := valuesOf(want.rows)
		if !ok1 || !ok2 {
			return "! manager.yml cannot be read"
		}
		var diffs []valueDiff
		diffValues(gv, wv, nil, &diffs)
		bv, _ := valuesOf(before.rows)
		c1 := got.rows == before.rows
		if len(diffs) == 0 {
			add("layout of manager.yml, same values")
		}
		for _, d := range diffs {
			if d.path[0] == "self_route" && d.want == nil && (d.got == "" || d.got == "traefik-manager") {
				continue
			}
			if by.gone && d.path[0] == "disabled_routes" && len(d.path) > 1 && at(gv, d.path[:2]) != nil && fmt.Sprint(d.got) == fmt.Sprint(at(bv, d.path)) {
				add(otherFile)
				continue
			}
			if set[foundByName] && d.path[0] != "disabled_routes" {
				continue
			}
			if by.on && d.path[0] == "disabled_routes" && at(gv, d.path[:min(2, len(d.path))]) == nil {
				add(foundByName)
				continue
			}
			if by.gone && d.path[0] == "disabled_routes" && len(d.path) > 1 && at(gv, d.path[:2]) == nil && at(bv, d.path[:2]) != nil {
				add("the disabled route with exactly this ID is deleted")
				continue
			}
			why := whyRow(d, at(bv, d.path), c1)
			if why == "" {
				return fmt.Sprintf("! manager.yml: %s: got %.120v, v1 %.120v", strings.Join(d.path, "."), d.got, d.want)
			}
			add(why)
		}
	}
	if len(reasons) == 0 && ga == wa && got.rows == before.rows && maps.Equal(got.files, before.files) && got.kept == before.kept && want.kept != before.kept {
		return sameRefusal
	}
	if len(reasons) == 0 && ga == wa && got.reads > want.reads {
		return "the files of the agent are read again"
	}
	if set[inItsFile] {
		reasons = slices.DeleteFunc(reasons, func(r string) bool { return r == oneFile || r == notFound })
	}
	return strings.Join(reasons, "; ")
}

const (
	foundByName = "the disabled route is found by its name"
	inItsFile   = "the route is edited in the file that has it, v1 writes a second one"
	oneFile     = "the route stays when the old and the new file are one file"
	notFound    = "a route that v1 does not find is switched off"
)

const sameRefusal = "the same refusal, v1 makes a backup first"

const otherFile = "a route of another file or server stays, v1 deletes it"

func whyRow(d valueDiff, was any, untouched bool) string {
	last := d.path[len(d.path)-1]
	switch {
	case last == "entry_point" && d.got == "websecure":
		return "an entry point whose name is not text is not used"
	case d.path[0] == "managed_middlewares" && len(d.path) > 1 && strings.Contains(d.path[1], "svc::") && strings.Contains(d.path[1], "-backend-") && d.want == nil:
		return "the row of a -backend- service that stays is kept"
	case d.path[0] == "managed_middlewares" && len(d.path) > 1 && strings.Contains(d.path[1], "tp::") && d.want == nil && was != nil:
		return "the row of a transport that stays is kept"
	case d.path[0] == "managed_middlewares" && len(d.path) > 1 && strings.Contains(d.path[1], "tp::") && d.got == nil:
		return "the row of the removed transport goes too"
	case untouched && d.path[0] != "disabled_routes" && d.path[0] != "managed_middlewares":
		return "manager.yml is not written when no row changes"
	case d.path[0] == "managed_middlewares" && len(d.path) == 2 && strings.Contains(last, "svc::") && strings.Contains(last, "-backend-") && d.want == nil && was != nil:
		return "the row of a -backend- service that stays is kept"
	case d.path[0] == "disabled_routes" && last == "source" && d.want == nil:
		return "the text of the disabled route is kept"
	case d.path[0] == "disabled_routes" && len(d.path) == 4 && d.path[2] == "router" && last == "priority" && d.got == nil && d.want != nil && fmt.Sprint(d.want) == fmt.Sprint(was):
		return "the priority goes when the request has none"
	case d.path[0] == "managed_middlewares" && len(d.path) == 2 && d.got == nil && (strings.Contains(last, "tp::")):
		return "the row of the removed transport goes too"
	case d.path[0] == "disabled_routes" && len(d.path) > 3 && (d.path[2] == "router" || d.path[2] == "service") && fmt.Sprint(d.want) == fmt.Sprint(was),
		d.path[0] == "disabled_routes" && len(d.path) > 3 && d.path[2] == "service" && d.path[3] == "loadBalancer" && d.got != nil && fmt.Sprint(d.got) != fmt.Sprint(was),
		d.path[0] == "managed_middlewares" && len(d.path) > 1 && strings.Contains(d.path[1], "tp::") && d.want == nil && was == nil:
		return "the edit of a disabled route is saved"
	case d.path[0] == "disabled_routes" && len(d.path) == 3 && (last == "configFile" || last == "serviceConfigFile") && d.got != nil && d.want != nil && fmt.Sprint(d.got) == fmt.Sprint(was):
		return "a disabled route stays in its file, v1 puts it into the first one"
	}
	return ""
}

func sameRowsOfText(got, want string) bool {
	var g, w []map[string]any
	if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil || len(g) != len(w) {
		return false
	}
	for i := range g {
		a, ok1 := g[i]["yaml"].(string)
		b, ok2 := w[i]["yaml"].(string)
		if !ok1 || !ok2 || a != b && !sameYAMLValues(a, b) {
			return false
		}
		delete(g[i], "yaml")
		delete(w[i], "yaml")
		if fmt.Sprint(g[i]) != fmt.Sprint(w[i]) {
			return false
		}
	}
	return true
}

func sameTextAnswer(got, want string) string {
	var g, w struct {
		Raw    *string
		Parsed any
	}
	if got == want || json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(want), &w) != nil || g.Raw == nil || w.Raw == nil {
		return ""
	}
	switch {
	case strings.ReplaceAll(*g.Raw, "\r", "") == strings.ReplaceAll(*w.Raw, "\r", ""):
		return "the line ends stay"
	case fmt.Sprint(g.Parsed) == fmt.Sprint(w.Parsed):
		return "layout of the text, same values"
	}
	return ""
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func reported(h *harness, w *httptest.ResponseRecorder, c Case, m Meta) bool {
	out := os.Getenv("TM_VIEWS_REPORT")
	if out == "" {
		return false
	}
	row := map[string]any{"key": strings.Join([]string{c.Setting, c.Caller, c.Request, c.Path}, "\t"), "status": c.Status, "got": w.Code, "listed": map[bool]string{true: "differs"}[c.Differs]}
	switch {
	case sameOutcome(h, w, c, m):
		row["kind"] = "same"
	default:
		got, want, before := outcomes(h, w, c)
		row["kind"], row["why"], row["body"], row["wantBody"] = "differs", whyEditDiffers(got, want, before, editedBy(c)), got.body, want.body
	}
	line, _ := json.Marshal(row)
	if f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		f.Write(append(line, '\n'))
		f.Close()
	}
	return true
}
