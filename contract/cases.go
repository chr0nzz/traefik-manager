package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Case struct {
	Name    string             `yaml:"name"`
	Method  string             `yaml:"method"`
	Path    string             `yaml:"path"`
	As      string             `yaml:"as"`
	JSON    any                `yaml:"json"`
	Form    map[string]string  `yaml:"form"`
	Raw     string             `yaml:"raw"`
	Headers map[string]string  `yaml:"headers"`
	CSRF    *bool              `yaml:"csrf"`
	Status  int                `yaml:"status"`
	Body    string             `yaml:"body"`
	Ignore  []string           `yaml:"ignore"`
	Unorder []string           `yaml:"unordered"`
	Files   []string           `yaml:"files"`
	Write   map[string]*string `yaml:"write"`
	Route   string             `yaml:"route"`
	Capture map[string]string  `yaml:"capture"`
	Differs *Differs           `yaml:"differs"`
	V2      *V2                `yaml:"v2"`
	V2Only  string             `yaml:"v2_only"`
}

type Differs struct {
	Status  int    `yaml:"status"`
	Why     string `yaml:"why"`
	LineEnd bool   `yaml:"line_end"`

	Files map[string]string `yaml:"files"`
}

func (c *Case) otherStatus(r *Result) bool {
	return c.Differs != nil && c.Differs.Status != 0 && r.Status == c.Differs.Status
}

func (c *Case) withoutDifferences(want, got *Result) *Result {
	if c.Differs == nil || len(c.Differs.Files) == 0 {
		return c.withoutLineEnds(want, got)
	}
	out := *got
	out.Files = map[string]string{}
	for name, text := range got.Files {
		if right, ok := c.Differs.Files[name]; ok && text == right {
			text = want.Files[name]
		}
		out.Files[name] = text
	}
	return &out
}

func (c *Case) withoutLineEnds(want, got *Result) *Result {
	if c.Differs == nil || !c.Differs.LineEnd {
		return got
	}
	out := *got
	out.Files = map[string]string{}
	for name, text := range got.Files {
		if text == want.Files[name]+"\n" {
			text = want.Files[name]
		}
		out.Files[name] = text
	}
	return &out
}

type CaseFile struct {
	Name     string
	Path     string
	Settings map[string]any    `yaml:"settings"`
	Env      map[string]string `yaml:"env"`
	Login    *bool             `yaml:"login"`
	V2Only   string            `yaml:"v2_only"`
	Setup    []Case            `yaml:"setup"`
	Cases    []Case            `yaml:"cases"`
}

var validAs = map[string]bool{"session": true, "apikey": true, "anon": true, "badkey": true, "guest": true}

func loadCaseFiles(dir, only string) ([]*CaseFile, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	var out []*CaseFile
	for _, p := range matches {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		if only != "" && !strings.HasPrefix(name, only) {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		cf := &CaseFile{Name: name, Path: p}
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(cf); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		if err := cf.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, cf)
	}
	return out, nil
}

func (cf *CaseFile) validate() error {
	seen := map[string]bool{}
	all := append(append([]Case{}, cf.Setup...), cf.Cases...)
	for i := range all {
		c := &all[i]
		if c.Name == "" || c.Method == "" || c.Path == "" {
			return fmt.Errorf("case %d: name, method and path are required", i)
		}
		if seen[c.Name] {
			return fmt.Errorf("duplicate case name %q", c.Name)
		}
		seen[c.Name] = true
		if c.As == "" {
			c.As = "session"
		}
		if !validAs[c.As] {
			return fmt.Errorf("case %q: unknown as %q", c.Name, c.As)
		}
		n := 0
		if c.JSON != nil {
			n++
		}
		if c.Form != nil {
			n++
		}
		if c.Raw != "" {
			n++
		}
		if n > 1 {
			return fmt.Errorf("case %q: use only one of json, form, raw", c.Name)
		}
		if c.Differs != nil && (c.Differs.Why == "" || c.Differs.Status < 400 && !((c.Differs.LineEnd || len(c.Differs.Files) > 0) && c.Differs.Status == 0)) {
			return fmt.Errorf("case %q: differs needs why and an error status, line_end or files", c.Name)
		}
		switch c.Body {
		case "", "json", "text", "skip":
		default:
			return fmt.Errorf("case %q: body must be json, text or skip", c.Name)
		}
	}
	for i := range cf.Setup {
		if cf.Setup[i].As == "" {
			cf.Setup[i].As = "session"
		}
	}
	for i := range cf.Cases {
		if cf.Cases[i].As == "" {
			cf.Cases[i].As = "session"
		}
	}
	return nil
}
