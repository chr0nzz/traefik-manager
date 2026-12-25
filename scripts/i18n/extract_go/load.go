package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const i18nPath = "internal/i18n"

type listed struct {
	ImportPath     string
	Dir            string
	Export         string
	GoFiles        []string
	IgnoredGoFiles []string
	Imports        []string
	Module         *struct {
		Main bool
		Path string
	}
	Error *struct{ Err string }
}

type source struct {
	path  string
	files []*ast.File
	types *types.Package
	info  *types.Info
}

type program struct {
	root     string
	fset     *token.FileSet
	packages []*source
	problems []string
}

func (p *program) where(pos token.Pos) string {
	at := p.fset.Position(pos)
	rel, err := filepath.Rel(p.root, at.Filename)
	if err != nil {
		rel = at.Filename
	}
	return fmt.Sprintf("%s:%d", filepath.ToSlash(rel), at.Line)
}

func list(root string) ([]listed, error) {
	args := []string{"list", "-e", "-export", "-deps", "-json=ImportPath,Dir,Export,GoFiles,IgnoredGoFiles,Imports,Module,Error"}
	for _, part := range []string{"cmd", "internal"} {
		if st, err := os.Stat(filepath.Join(root, part)); err == nil && st.IsDir() {
			args = append(args, "./"+part+"/...")
		}
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, strings.TrimSpace(errs.String()))
	}
	var all []listed
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var l listed
		if err := dec.Decode(&l); errors.Is(err, io.EOF) {
			return all, nil
		} else if err != nil {
			return nil, err
		}
		if l.Error != nil {
			return nil, fmt.Errorf("%s: %s", l.ImportPath, l.Error.Err)
		}
		all = append(all, l)
	}
}

type mixed struct {
	own    map[string]*types.Package
	others types.Importer
}

func (m mixed) Import(path string) (*types.Package, error) {
	if p := m.own[path]; p != nil {
		return p, nil
	}
	return m.others.Import(path)
}

func load(root string) (*program, error) {
	all, err := list(root)
	if err != nil {
		return nil, err
	}
	p := &program{root: root, fset: token.NewFileSet()}
	exports := map[string]string{}
	for _, l := range all {
		exports[l.ImportPath] = l.Export
	}
	from := mixed{own: map[string]*types.Package{}, others: importer.ForCompiler(p.fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no package %s", path)
		}
		return os.Open(exports[path])
	})}
	for _, l := range all {
		if l.Module == nil || !l.Module.Main {
			continue
		}
		s := &source{path: strings.TrimPrefix(l.ImportPath, l.Module.Path+"/"), info: &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{}}}
		for _, name := range l.GoFiles {
			file, err := parser.ParseFile(p.fset, filepath.Join(l.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			s.files = append(s.files, file)
		}
		conf := types.Config{Importer: from, GoVersion: ""}
		s.types, err = conf.Check(l.ImportPath, p.fset, s.files, s.info)
		if err != nil {
			return nil, err
		}
		from.own[l.ImportPath] = s.types
		if forTests(l.Imports) {
			continue
		}
		for _, name := range l.IgnoredGoFiles {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			text, err := os.ReadFile(filepath.Join(l.Dir, name))
			if err != nil {
				return nil, err
			}
			if strings.Contains(string(text), i18nPath+`"`) {
				p.problems = append(p.problems, s.path+"/"+name+": holds texts but is not built for Linux, so they are not read")
			}
		}
		p.packages = append(p.packages, s)
	}
	return p, nil
}

func forTests(imports []string) bool {
	for _, path := range imports {
		if path == "testing" {
			return true
		}
	}
	return false
}
