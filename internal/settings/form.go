package settings

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type UnreadableError struct{ Reason string }

func (e *UnreadableError) Error() string {
	return e.Reason + ", so nothing was saved. Fix or restore the file first"
}

func (s *Store) document(blob []byte) (yamlrt.Map, loadState) {
	data, err := Document(blob)
	if err != nil {
		return nil, loadState{unreadable: s.Path + " could not be parsed as a settings document", reason: err}
	}
	return data, loadState{}
}

func (s *Store) file() ownfile.File {
	return ownfile.File{Path: s.Path, Private: true, Locked: true, Owner: s.KeepOwner, Max: maxSettingsBytes, Info: s.Info, Warn: s.Warn, Value: stored}
}

func stored(blob []byte) (any, error) {
	data, err := Document(blob)
	if err != nil || len(data) == 0 {
		return nil, err
	}
	return data, nil
}

func (s *Store) storeYAML(doc any) error {
	body, err := yamlrt.Marshal(doc)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(s.Path, body, fileio.Options{Private: true, Locked: true, KeepOwner: s.KeepOwner, Logger: s.Info})
}

func (s *Store) isYAML() bool {
	doc, err := s.file().Read()
	return err == nil && doc.Form == ownfile.YAML
}

func (s *Store) forget() {
	s.mu.Lock()
	s.cacheHave = false
	s.mu.Unlock()
}

func (s *Store) Seal() (sealed bool, err error) {
	unlock := s.Lock()
	defer unlock()
	current, seen := s.plainSecrets()
	if !seen {
		return false, nil
	}
	doc, err := s.build(s.carriedFrom(current))
	if err != nil {
		return false, err
	}
	if s.isYAML() {
		err = s.saved(s.storeYAML(doc))
	} else {
		err = s.saved(s.file().Write(doc))
	}
	return err == nil, err
}

func (s *Store) plainSecrets() (current yamlrt.Map, seen bool) {
	s.forget()
	s.Secrets.ClearPlaintextSeen()
	current, unreadable := s.LoadState()
	seen = s.Secrets.PlaintextSeen()
	s.Secrets.ClearPlaintextSeen()
	return current, seen && unreadable == ""
}

func (s *Store) Convert() (converted bool, err error) {
	unlock, ok := fileio.StrictLock(s.Path)
	if !ok {
		return false, errors.New("its lock file cannot be used")
	}
	defer unlock()
	if _, unreadable := s.LoadState(); unreadable != "" {
		return false, errors.New(unreadable)
	}
	file := s.file()
	doc, err := file.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || doc.Form != ownfile.YAML {
		return false, err
	}
	body, err := s.sameAsJSON(doc.Value.(yamlrt.Map))
	if err != nil {
		return false, err
	}
	if err := file.WriteJSON(doc.Value); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.cacheSum = sha256.Sum256(body)
	s.mu.Unlock()
	return true, nil
}

func (s *Store) sameAsJSON(data yamlrt.Map) ([]byte, error) {
	body, err := ownfile.Marshal(data)
	if err != nil {
		return nil, err
	}
	quiet := &Store{Path: s.Path, Env: s.Env, Catalogs: s.Catalogs, Secrets: &auth.Secrets{ConfigDir: s.dir(), Getenv: s.getenv}}
	again, err := Document(body)
	if err != nil {
		return nil, err
	}
	var loaded [2]yamlrt.Map
	for i, m := range []yamlrt.Map{data, again} {
		defaults, err := quiet.Defaults()
		if err != nil {
			return nil, err
		}
		if loaded[i], err = quiet.merge(defaults, m); err != nil {
			return nil, err
		}
	}
	for _, it := range loaded[0] {
		if v, _ := loaded[1].Get(it.Key); !reflect.DeepEqual(withoutMadeIDs(it.Key, v), withoutMadeIDs(it.Key, it.Value)) {
			return nil, fmt.Errorf("the value of %s would change", it.Key)
		}
	}
	if !reflect.DeepEqual(HeldIn(data), HeldIn(again)) {
		return nil, errors.New("a sign-in setting would change")
	}
	return body, nil
}

func withoutMadeIDs(key string, v any) any {
	list, ok := v.([]any)
	if key != "notification_channels" || !ok {
		return v
	}
	out := make([]any, len(list))
	for i, e := range list {
		out[i] = e
		if m, ok := e.(yamlrt.Map); ok {
			out[i] = slices.DeleteFunc(slices.Clone(m), func(it yamlrt.Item) bool { return it.Key == "id" })
		}
	}
	return out
}
