package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"text/template/parse"
)

const pageFolder = "internal/pages/templates"

var textArgs = map[string]int{"t": 1, "tp": 2}

type page struct {
	tracer     *tracer
	name, text string
	piped      map[*parse.CommandNode]bool
}

func (t *tracer) readPages() error {
	root := filepath.Join(t.root, filepath.FromSlash(pageFolder))
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(t.root, path)
		if err != nil {
			return err
		}
		p := page{tracer: t, name: filepath.ToSlash(rel), text: string(raw), piped: map[*parse.CommandNode]bool{}}
		trees := map[string]*parse.Tree{}
		tree := parse.New(p.name)
		tree.Mode = parse.SkipFuncCheck
		if _, err := tree.Parse(p.text, "", "", trees); err != nil {
			return err
		}
		for _, one := range trees {
			if one.Root != nil {
				p.walk(reflect.ValueOf(one.Root))
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (p page) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			p.walk(v.Elem())
		}
	case reflect.Slice:
		for i := range v.Len() {
			p.walk(v.Index(i))
		}
	case reflect.Pointer:
		if v.IsNil() || v.Type() == reflect.TypeFor[*parse.Tree]() {
			return
		}
		if pipe, ok := v.Interface().(*parse.PipeNode); ok {
			p.pipe(pipe)
		}
		if cmd, ok := v.Interface().(*parse.CommandNode); ok {
			p.command(cmd)
		}
		p.walk(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				p.walk(v.Field(i))
			}
		}
	}
}

func named(cmd *parse.CommandNode) (string, int) {
	if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok {
		return id.Ident, textArgs[id.Ident]
	}
	return "", 0
}

func (p page) at(pos parse.Pos) string {
	return fmt.Sprintf("%s:%d", p.name, 1+strings.Count(p.text[:min(int(pos), len(p.text))], "\n"))
}

func (p page) refuse(cmd *parse.CommandNode, why string) {
	p.tracer.errors[p.at(cmd.Pos)+": "+why] = true
}

func (p page) pipe(pipe *parse.PipeNode) {
	for i, cmd := range pipe.Cmds {
		if name, texts := named(cmd); texts > 0 && i > 0 {
			p.piped[cmd] = true
			p.refuse(cmd, name+" takes its text from a pipe, not a constant")
		}
	}
}

func (p page) command(cmd *parse.CommandNode) {
	name, count := named(cmd)
	if count == 0 || p.piped[cmd] {
		return
	}
	texts := make([]string, 0, count)
	for _, arg := range cmd.Args[1:min(count+1, len(cmd.Args))] {
		text, ok := arg.(*parse.StringNode)
		if !ok {
			p.refuse(cmd, "the text is not a constant")
			return
		}
		texts = append(texts, text.Text)
	}
	if len(texts) < count || texts[count-1] == "" {
		p.refuse(cmd, name+" has no text")
		return
	}
	m := message{Msgid: texts[count-1], Location: p.at(cmd.Pos)}
	if count == 2 {
		m.Context = &texts[0]
	}
	values := cmd.Args[count+1:]
	g := &given{names: map[string]bool{}}
	for i := 0; i < len(values); i += 2 {
		key, ok := values[i].(*parse.StringNode)
		if !ok || i+1 == len(values) {
			p.refuse(cmd, "a value has no constant name")
			return
		}
		g.names[key.Text] = true
	}
	if why := placeholders(m, g); why != "" {
		p.refuse(cmd, fmt.Sprintf("%q %s", m.Msgid, why))
		return
	}
	p.tracer.messages = append(p.tracer.messages, m)
}
