package ownfile

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	MaxSize      = 32 << 20
	BackupSuffix = ".before-json"

	maxBackups = 100
)

var errNoName = errors.New("no free backup name")

type UnreadableError struct {
	Path string
	Err  error
}

func (e *UnreadableError) Error() string { return fmt.Sprintf("%s cannot be read: %v", e.Path, e.Err) }
func (e *UnreadableError) Unwrap() error { return e.Err }

type File struct {
	Path    string
	Private bool
	Locked  bool
	Owner   bool
	Max     int
	Info    *log.Logger
	Warn    *log.Logger

	Value func([]byte) (any, error)
	Old   []byte
}

func (f File) Read() (Doc, error) {
	doc, _, err := f.read()
	return doc, err
}

func (f File) read() (Doc, []byte, error) {
	blob, err := fileio.ReadRegular(f.Path, MaxSize)
	if err != nil {
		return Doc{}, nil, err
	}
	doc, err := f.parse(blob)
	if err != nil {
		return Doc{}, blob, &UnreadableError{Path: f.Path, Err: err}
	}
	return doc, blob, nil
}

func (f File) parse(blob []byte) (Doc, error) {
	if f.Value == nil {
		return Parse(blob)
	}
	v, err := f.Value(blob)
	form := YAML
	if v == nil {
		form = Blank
	} else if isJSON(blob) {
		form = JSON
	}
	return Doc{Value: v, Form: form}, err
}

func (f File) limit() int {
	if f.Max > 0 {
		return f.Max
	}
	return MaxSize
}

func (f File) tooLarge(body []byte) error {
	if len(body) > f.limit() {
		return fmt.Errorf("it would be larger than %d MB", f.limit()>>20)
	}
	return nil
}

func (f File) readableByV1(body []byte) error {
	if err := f.tooLarge(body); err != nil {
		return err
	}
	if _, err := NewV1Reader(len(body)).Parse(string(body)); err != nil {
		return fmt.Errorf("v1 could not read it as JSON: %w", err)
	}
	return nil
}

func (f File) Write(v any) error { return f.write(v, false) }

func (f File) WriteJSON(v any) error { return f.write(v, true) }

func (f File) write(v any, onlyJSON bool) error {
	body, err := Marshal(v)
	if err != nil {
		return err
	}
	blob, err := fileio.ReadRegular(f.Path, MaxSize)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !isJSON(blob):
		doc, err := f.parse(blob)
		if err != nil {
			return &UnreadableError{Path: f.Path, Err: err}
		}
		if doc.Form == YAML {
			if err := f.readableByV1(body); err != nil {
				if onlyJSON {
					return err
				}
				if text, err := f.asYAML(body); err == nil {
					return f.replace(text)
				}
			}
		}
		if err := f.tooLarge(body); err != nil {
			return err
		}
		if doc.Form != Blank {
			if f.Old != nil {
				blob = f.Old
			}
			err := f.backup(blob)
			if errors.Is(err, errNoName) && !onlyJSON && doc.Form == YAML {
				if text, err := f.asYAML(body); err == nil {
					return f.replace(text)
				}
			}
			if err != nil {
				return fmt.Errorf("no backup of %s could be made, so it is not written over: %w", f.Path, err)
			}
		}
	}
	return f.replace(body)
}

func (f File) asYAML(body []byte) ([]byte, error) {
	v, _, err := parseJSON(string(body))
	if err != nil {
		return nil, err
	}
	text, err := yamlrt.Marshal(v)
	if err != nil {
		return nil, err
	}
	return text, f.readableByV1(text)
}

func (f File) replace(body []byte) error {
	if err := f.tooLarge(body); err != nil {
		return err
	}
	return fileio.WriteAtomic(f.Path, body, fileio.Options{Private: f.Private, Locked: f.Locked, KeepOwner: f.Owner, Logger: f.Info})
}

func (f File) Convert() (bool, error) {
	doc, _, err := f.read()
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || doc.Form == JSON || doc.Form == Blank {
		return false, err
	}
	return true, f.WriteJSON(doc.Value)
}

func (f File) backup(blob []byte) error {
	if keptBeside(f.Path, blob) {
		return nil
	}
	st, err := os.Stat(f.Path)
	if err != nil {
		return err
	}
	mode := st.Mode().Perm()
	if f.Private {
		mode &= fileio.SecretMode
	}
	var free []string
	for n := range maxBackups {
		path := f.Path + BackupSuffix
		if n > 0 {
			path = fmt.Sprintf("%s-%d", path, n)
		}
		old, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			free = append(free, path)
		case err != nil:
			return err
		case old.Mode().IsRegular() && old.Size() == int64(len(blob)):
			if kept, err := fileio.ReadRegularNoFollow(path, old.Size()); err == nil && bytes.Equal(kept, blob) {
				return nil
			}
		}
	}
	owner := st
	if !f.Owner {
		owner = nil
	}
	for _, path := range free {
		err := fileio.WriteNew(path, blob, mode, owner)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err == nil && f.Info != nil {
			f.Info.Printf("Kept the old %s as %s before storing it as JSON", f.Path, path)
		}
		return err
	}
	return errNoName
}
