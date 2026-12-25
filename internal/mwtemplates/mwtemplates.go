package mwtemplates

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const maxName = 100

var (
	ErrNotFound = errors.New("no such template")
	ErrNoName   = errors.New("a template needs a name")
	errShape    = errors.New("templates is not a list")
)

type RefusedError struct {
	Path string
	Err  error
}

func (e *RefusedError) Error() string { return fmt.Sprintf("%s was not saved: %v", e.Path, e.Err) }
func (e *RefusedError) Unwrap() error { return e.Err }

func (e *RefusedError) Reason() string {
	var no syscall.Errno
	if errors.As(e.Err, &no) {
		text := no.Error()
		return strings.ToUpper(text[:1]) + text[1:]
	}
	var unreadable *ownfile.UnreadableError
	if errors.As(e.Err, &unreadable) {
		return unreadable.Err.Error()
	}
	return strings.ReplaceAll(e.Err.Error(), filepath.Dir(e.Path)+"/", "")
}

type Template struct {
	ID   string
	Name string
	YAML string
}

type Store struct {
	Path  string
	NewID func() string
	Info  *log.Logger
	Warn  *log.Logger
}

func Path(settingsPath string) string {
	return filepath.Join(filepath.Dir(settingsPath), "templates.yml")
}

func (s Store) file() ownfile.File {
	return ownfile.File{Path: s.Path, Private: true, Locked: true, Info: s.Info}
}

func cut(name string) string {
	n := 0
	for i := range name {
		if n == maxName {
			return name[:i]
		}
		n++
	}
	return name
}

func cleanName(name string) string { return cut(settings.PyStrip(name)) }

func text(m yamlrt.Map, key string) string {
	v, ok := m.Get(key)
	if !ok {
		return ""
	}
	return settings.PyStr(v)
}

func (s Store) load() ([]Template, error) {
	doc, err := s.file().Read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !settings.Truthy(doc.Value) {
		return nil, nil
	}
	top, ok := doc.Value.(yamlrt.Map)
	raw, _ := top.Get("templates")
	list, isList := raw.([]any)
	if !ok || !isList && settings.Truthy(raw) {
		return nil, &ownfile.UnreadableError{Path: s.Path, Err: errShape}
	}
	var out []Template
	for _, v := range list {
		m, _ := v.(yamlrt.Map)
		id, _ := m.Get("id")
		name, _ := m.Get("name")
		if settings.Truthy(id) && settings.Truthy(name) {
			out = append(out, Template{ID: settings.PyStr(id), Name: cut(settings.PyStr(name)), YAML: text(m, "yaml")})
		}
	}
	return out, nil
}

func (s Store) List() []Template {
	list, err := s.load()
	if err != nil && s.Warn != nil {
		s.Warn.Print("Could not read templates.yml, so no middleware templates are shown")
	}
	return list
}

func (s Store) change(edit func([]Template) ([]Template, error)) error {
	unlock := fileio.Lock(s.Path)
	defer unlock()
	list, err := s.load()
	if err != nil {
		return &RefusedError{Path: s.Path, Err: err}
	}
	if list, err = edit(list); err != nil {
		return err
	}
	items := make([]any, len(list))
	for i, t := range list {
		items[i] = yamlrt.Map{{Key: "id", Value: t.ID}, {Key: "name", Value: t.Name}, {Key: "yaml", Value: t.YAML}}
	}
	if err := s.file().Write(yamlrt.Map{{Key: "templates", Value: items}}); err != nil {
		return &RefusedError{Path: s.Path, Err: err}
	}
	return nil
}

func (s Store) Create(name, body string) (Template, error) {
	t := Template{Name: cleanName(name), YAML: settings.PyStrip(body)}
	if t.Name == "" {
		return t, ErrNoName
	}
	if t.ID = newID(); s.NewID != nil {
		t.ID = s.NewID()
	}
	return t, s.change(func(list []Template) ([]Template, error) { return append(list, t), nil })
}

func (s Store) Update(id string, name, body *string) error {
	return s.change(func(list []Template) ([]Template, error) {
		for i := range list {
			if list[i].ID != id {
				continue
			}
			if name != nil {
				if list[i].Name = cleanName(*name); list[i].Name == "" {
					return nil, ErrNoName
				}
			}
			if body != nil {
				list[i].YAML = *body
			}
			return list, nil
		}
		return nil, ErrNotFound
	})
}

func (s Store) Delete(id string) error {
	return s.change(func(list []Template) ([]Template, error) {
		kept := list[:0]
		for _, t := range list {
			if t.ID != id {
				kept = append(kept, t)
			}
		}
		return kept, nil
	})
}

func (s Store) Convert() error {
	unlock := fileio.Lock(s.Path)
	defer unlock()
	if _, err := s.load(); err != nil {
		return err
	}
	if _, err := s.file().Convert(); err != nil {
		return err
	}
	fileio.TightenSecretFile(s.Path, s.Info, s.Info)
	return nil
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
