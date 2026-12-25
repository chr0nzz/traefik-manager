package command

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/launcher"
)

const (
	configName = "gunicorn.conf.py"
	configMax  = 1 << 20
)

type fileValue struct {
	list []string
	line int
}

func (v fileValue) text() string { return strings.TrimSpace(strings.Join(v.list, "")) }

type gunicornFile struct {
	path   string
	values map[string]fileValue
	wrong  map[string]sourceError
}

type literal int

const (
	oneText literal = 1 << iota
	number
	texts
	yesNo
	certName
	unset
)

var (
	fileNames = map[string]struct {
		option string
		takes  literal
		way    string
	}{
		"bind":             {"--bind", oneText | texts, `"text" or ["text"]`},
		"certfile":         {"--certfile", oneText | unset, `"text"`},
		"keyfile":          {"--keyfile", oneText | unset, `"text"`},
		"ca_certs":         {"--ca-certs", oneText | unset, `"text"`},
		"cert_reqs":        {"--cert-reqs", oneText | number | certName, "0, 1, 2 or ssl.CERT_REQUIRED"},
		"user":             {"--user", oneText | number | unset, `"text" or a number`},
		"group":            {"--group", oneText | number | unset, `"text" or a number`},
		"initgroups":       {"--initgroups", yesNo, "True or False"},
		"graceful_timeout": {"--graceful-timeout", number, "a number"},
		"raw_env":          {"--env", oneText | texts, `["NAME=value"]`},
		"chdir":            {"--chdir", oneText, `"text"`},
		"ssl_context":      {},
	}
	plainNumber = regexp.MustCompile(`^(?:0|[1-9][0-9]*(?:_[0-9]+)*)$`)
	certNames   = map[string]string{"CERT_NONE": "0", "CERT_OPTIONAL": "1", "CERT_REQUIRED": "2"}
	anyName     = []string{"exec", "eval", "globals", "locals", "vars", "setattr"}
	anyMember   = []string{"__dict__", "__setattr__", "__builtins__", "__globals__", "f_globals", "f_locals"}
	inText      = slices.Concat(anyName, anyMember, []string{"modules"})
	inBraces    = regexp.MustCompile(`\{[^{}]*(?:\b(` + strings.Join(inText, "|") + `)\b|cfg\s*\.\s*(set)\b|["'](` + strings.Join(slices.Sorted(maps.Keys(fileNames)), "|") + `)["'])`)
	octal       = regexp.MustCompile(`\\[0-7]{1,3}`)
	suites      = []string{"if", "elif", "else", "while", "for", "try", "except", "finally", "with", "def", "class"}
	assigns     = []string{"=", "+=", "-=", "*=", "/=", "//=", "%=", "@=", "&=", "|=", "^=", ">>=", "<<=", "**="}
)

var imageFolder = "/app"

const shippedNumber = `
def _int(name, default, low, high):
    try:
        value = int(str(os.environ.get(name, '')).strip() or default)
    except ValueError:
        return default
    return max(low, min(high, value))
`

var shippedValues = map[string]string{
	"bind":             "os . environ . get ( 'GUNICORN_BIND' , '0.0.0.0:5000' )",
	"graceful_timeout": "_int ( 'GUNICORN_GRACEFUL_TIMEOUT' , 30 , 5 , 300 )",
}

func readGunicornFile(path string) (gunicornFile, error) {
	f := gunicornFile{path: path, values: map[string]fileValue{}, wrong: map[string]sourceError{}}
	fi, err := os.Stat(path)
	if err != nil {
		return f, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > configMax {
		return f, errors.New("it is no file with settings")
	}
	in, err := os.Open(path)
	if err != nil {
		return f, err
	}
	defer in.Close()
	raw, err := io.ReadAll(io.LimitReader(in, configMax+1))
	if err != nil {
		return f, err
	}
	src, err := plainSource(raw)
	if err != nil {
		return f, err
	}
	lines, err := sourceLines(src)
	if err != nil {
		return f, err
	}
	shipped := strings.Contains("\n"+src, shippedNumber)
	for _, l := range lines {
		if err := f.look(l, shipped); err != nil {
			return f, err
		}
	}
	return f, nil
}

func (f *gunicornFile) look(l sourceLine, shipped bool) error {
	for i, t := range l.tokens {
		if t.kind != nameToken {
			continue
		}
		member := i > 0 && l.tokens[i-1].is(".")
		if slices.Contains(anyMember, t.text) || slices.Contains(anyName, t.text) || t.text == "modules" && (member || l.tokens[0].named("from")) {
			return sourceError{t.line, fmt.Sprintf("%s can set any name", t.text)}
		}
		if t.text == "set" && member && i > 1 && l.tokens[i-2].named("cfg") && (i+2 >= len(l.tokens) || !l.tokens[i+1].is("(") || !fixedText(l.tokens[i+2])) {
			return sourceError{t.line, "cfg.set can set any name"}
		}
	}
	parts, header := statements(l.tokens)
	for n, part := range parts {
		if star := slices.IndexFunc(part, func(t pyToken) bool { return t.is("*") }); part[0].named("from") && star > 0 {
			return sourceError{part[0].line, "'import *' can set any name"}
		}
		if err := f.texts(part); err != nil {
			return err
		}
		if n == 0 && header {
			f.reads(part)
			continue
		}
		f.statement(part, l.indented || header, shipped)
	}
	return nil
}

func (f *gunicornFile) texts(part []pyToken) error {
	value := part
	if len(part) > 2 && part[0].kind == nameToken && part[1].is("=") {
		value = part[2:]
	}
	for _, t := range value {
		if t.kind == otherText && inBraces.MatchString(t.text) {
			return sourceError{t.line, "a text with { } in it can set any name"}
		}
	}
	if constant(value) {
		return nil
	}
	for i := 0; i < len(value); i++ {
		if value[i].kind != textToken && value[i].kind != otherText {
			continue
		}
		var b strings.Builder
		line := value[i].line
		for ; i < len(value) && (value[i].kind == textToken || value[i].kind == otherText || value[i].is("+")); i++ {
			if !value[i].is("+") && b.Len() <= longestName {
				b.WriteString(spelled(value[i]))
			}
		}
		text := strings.TrimSpace(b.String())
		if slices.Contains(inText, text) {
			return sourceError{line, fmt.Sprintf("%s can set any name", text)}
		}
		if _, watched := fileNames[text]; watched {
			f.refuse(text, line, text+" is named in a text, so it may be set when the file runs")
		}
	}
	return nil
}

const longestName = 64

func fixedText(t pyToken) bool {
	return t.kind == textToken || t.kind == otherText && !strings.Contains(t.text, "{")
}

func spelled(t pyToken) string {
	if t.kind == textToken || len(t.text) > 4*longestName {
		return t.text
	}
	return octal.ReplaceAllStringFunc(t.text, func(s string) string {
		n, _ := strconv.ParseUint(s[1:], 8, 32)
		return string(rune(n))
	})
}

func constant(value []pyToken) bool {
	return !slices.ContainsFunc(value, func(t pyToken) bool {
		switch t.kind {
		case nameToken:
			return t.text != "True" && t.text != "False" && t.text != "None"
		case signToken:
			return !strings.Contains("()[]{},:-", t.text)
		}
		return false
	})
}

func statements(tokens []pyToken) (parts [][]pyToken, header bool) {
	first := tokens[0]
	if first.named("async") && len(tokens) > 1 {
		tokens = tokens[1:]
		first = tokens[0]
	}
	colon, lambdas := -1, 0
	for i, t := range tokens {
		if t.depth > 0 {
			continue
		}
		if t.named("lambda") {
			lambdas++
		}
		if t.is(":") {
			if lambdas == 0 {
				colon = i
				break
			}
			lambdas--
		}
	}
	soft := (first.named("match") || first.named("case")) && colon > 1 && !slices.ContainsFunc(tokens[:colon], func(t pyToken) bool { return t.depth == 0 && t.is("=") })
	if colon >= 0 && first.kind == nameToken && (soft || slices.Contains(suites, first.text)) {
		parts, header = append(parts, tokens[:colon]), true
		tokens = tokens[colon+1:]
	}
	start := 0
	for i, t := range tokens {
		if t.depth == 0 && t.is(";") {
			if i > start {
				parts = append(parts, tokens[start:i])
			}
			start = i + 1
		}
	}
	if start < len(tokens) {
		parts = append(parts, tokens[start:])
	}
	return parts, header
}

func (f *gunicornFile) refuse(name string, line int, why string) {
	if _, known := f.wrong[name]; !known {
		f.wrong[name] = sourceError{line, why}
	}
}

func (f *gunicornFile) statement(part []pyToken, nested, shipped bool) {
	name := part[0].text
	rule, watched := fileNames[name]
	if part[0].kind != nameToken || !watched || rule.option == "" || len(part) < 3 || !part[1].is("=") {
		f.reads(part)
		return
	}
	f.reads(part[2:])
	line := part[0].line
	if nested {
		f.refuse(name, line, name+" is set inside another block")
		return
	}
	if _, twice := f.values[name]; twice {
		f.refuse(name, line, name+" is set twice")
		return
	}
	value, ok := plainValue(part[2:], rule.takes)
	if !ok && !((shipped || name == "bind") && written(part[2:]) == shippedValues[name]) {
		f.refuse(name, line, fmt.Sprintf("%s is not written as %s", name, rule.way))
		return
	}
	f.values[name] = fileValue{value, line}
}

func (f *gunicornFile) reads(part []pyToken) {
	lastAssign := -1
	for i, t := range part {
		if t.depth == 0 && t.kind == signToken && slices.Contains(assigns, t.text) {
			lastAssign = i
		}
	}
	in := -1
	if part[0].named("for") {
		in = slices.IndexFunc(part, func(t pyToken) bool { return t.depth == 0 && t.named("in") })
	}
	bound := false
	for i, t := range part {
		if t.named("as") {
			bound = true
		}
		if _, watched := fileNames[t.text]; t.kind != nameToken || !watched || i > 0 && part[i-1].is(".") {
			continue
		}
		next := pyToken{}
		if i+1 < len(part) {
			next = part[i+1]
		}
		sets := next.is(":=")
		if keyword := t.inner == '(' && next.is("="); !keyword {
			sets = sets || i < lastAssign
		}
		switch first := part[0]; {
		case first.kind != nameToken:
		case slices.Contains([]string{"import", "from", "global", "nonlocal", "del", "class", "case"}, first.text) && !(first.text == "case" && lastAssign >= 0):
			sets = true
		case first.text == "def":
			sets = sets || i == 1
		case first.text == "for":
			sets = sets || in < 0 || i < in
		case first.text == "with" || first.text == "except":
			sets = sets || bound
		}
		if sets {
			f.refuse(t.text, t.line, t.text+" is set in a way that needs the file to run")
		}
	}
}

func written(value []pyToken) string {
	var words []string
	for _, t := range value {
		if t.kind == textToken {
			words = append(words, "'"+t.text+"'")
			continue
		}
		words = append(words, t.text)
	}
	return strings.Join(words, " ")
}

func plainValue(value []pyToken, takes literal) ([]string, bool) {
	first := value[0]
	switch {
	case first.kind == textToken && takes&oneText != 0:
		text, ok := joined(value)
		return []string{text}, ok
	case len(value) == 1 && first.kind == numberToken && takes&number != 0:
		return []string{strings.ReplaceAll(first.text, "_", "")}, plainNumber.MatchString(first.text)
	case len(value) == 1 && first.named("None") && takes&unset != 0:
		return []string{}, true
	case len(value) == 1 && takes&yesNo != 0:
		return []string{first.text}, first.named("True") || first.named("False")
	case len(value) == 3 && first.named("ssl") && value[1].is(".") && takes&certName != 0:
		n, known := certNames[value[2].text]
		return []string{n}, known
	case first.is("[") && value[len(value)-1].is("]") && takes&texts != 0:
		out, start := []string{}, 1
		for i := 1; i < len(value); i++ {
			if !value[i].is(",") && i < len(value)-1 {
				continue
			}
			if i == start {
				return out, i == len(value)-1
			}
			text, ok := joined(value[start:i])
			if !ok {
				return nil, false
			}
			out, start = append(out, text), i+1
		}
		return out, true
	}
	return nil, false
}

func joined(tokens []pyToken) (string, bool) {
	var b strings.Builder
	for _, t := range tokens {
		if t.kind != textToken {
			return "", false
		}
		b.WriteString(t.text)
	}
	return b.String(), len(tokens) > 0 && !strings.ContainsAny(b.String(), "\x00\n\r")
}

func (c *Command) shippedConfig() string {
	folder := strings.TrimSpace(c.env("TM_APP_DIR"))
	if folder == "" {
		folder = imageFolder
	}
	return filepath.Join(folder, configName)
}

func (c *Command) start() int {
	path, native := c.shippedConfig(), strings.TrimSpace(c.env("TM_APP_DIR")) != ""
	if strings.TrimSpace(c.env(argsName)) != "" {
		args := []string{"app:app"}
		if !native {
			args = []string{"--config", path, "app:app"}
		}
		return c.gunicornWith(args, argsName+" is from version 1. Set TM_BIND for the address, let Traefik serve HTTPS, and take the variable away")
	}
	if _, err := os.Lstat(path); err != nil || native {
		return c.Serve(launcher.TLSFiles{})
	}
	if f, err := readGunicornFile(path); err == nil && f.empty() {
		return c.Serve(launcher.TLSFiles{})
	}
	return c.gunicornWith([]string{"--config", path, "app:app"}, "The settings of gunicorn in "+path+" are from version 1. Set TM_BIND for the address, let Traefik serve HTTPS, and take the file away")
}

func (f gunicornFile) empty() bool {
	for _, v := range f.values {
		if len(v.list) > 0 {
			return false
		}
	}
	return len(f.wrong) == 0
}

func (c *Command) configFile(named string) (gunicornFile, error) {
	none := gunicornFile{}
	if module, is := strings.CutPrefix(named, "python:"); is {
		return none, fmt.Errorf("--config python:%s is a Python module and cannot be read. Name a file with plain values, or put the options on the command line instead", module)
	}
	path := strings.TrimPrefix(named, "file:")
	if named == "" {
		path = configName
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return none, err
	}
	f, err := readGunicornFile(full)
	if err == nil {
		return f, nil
	}
	if _, there := os.Lstat(full); errors.Is(there, os.ErrNotExist) && (named == "" || full == c.shippedConfig()) {
		return none, nil
	}
	const instead = "Traefik Manager reads this file without running it. Put --bind, --certfile, --keyfile, --ca-certs and --cert-reqs on the command line instead and take --config or the file away"
	var at sourceError
	if errors.As(err, &at) {
		return none, fmt.Errorf("%s %w. %s", full, at, instead)
	}
	var known *os.PathError
	if errors.As(err, &known) {
		err = known.Err
	}
	return none, fmt.Errorf("%s cannot be read: %w. %s", full, err, instead)
}

func (g *gunicornArgs) under(f gunicornFile) error {
	given := func(name string) bool {
		switch name {
		case "bind":
			return len(g.bind) > 0
		case "raw_env":
			return len(g.env) > 0
		}
		_, has := g.last[fileNames[name].option]
		return has
	}
	var first *sourceError
	option := ""
	for name, wrong := range f.wrong {
		if !given(name) && (first == nil || wrong.line < first.line) {
			first, option = &wrong, fileNames[name].option
		}
	}
	if first != nil && option == "" {
		return fmt.Errorf("%s line %d: ssl_context is a hook and there is no option for it. Take it out and use --certfile, --keyfile, --ca-certs and --cert-reqs on the command line instead", f.path, first.line)
	}
	if first != nil {
		return fmt.Errorf("%s %w. Traefik Manager reads this file without running it. Put %s on the command line instead", f.path, *first, option)
	}
	for name, value := range f.values {
		switch {
		case len(value.list) == 0 || given(name):
		case (name == "bind" || name == "raw_env") && value.text() == "":
		case name == "bind":
			g.bind = value.list
		case name == "raw_env":
			g.env = value.list
		case name == "initgroups" && value.text() != "True":
		default:
			g.last[fileNames[name].option] = value.text()
		}
	}
	return nil
}
