package agentstore

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var SecretFields = []string{"api_key", "crowdsec_api_key", "crowdsec_machine_password", "git_backup_token"}

func IsSecret(field string) bool {
	for _, f := range SecretFields {
		if f == field {
			return true
		}
	}
	return false
}

type Agent struct {
	fields yamlrt.Map
	sealed map[string]string
}

func New(fields yamlrt.Map) Agent { return Agent{fields: append(yamlrt.Map(nil), fields...)} }

func (a Agent) Fields() yamlrt.Map { return a.fields }

func (a Agent) Get(key string) any {
	v, _ := a.fields.Get(key)
	return v
}

func (a Agent) Text(key string) string {
	v, ok := a.fields.Get(key)
	if !ok || !settings.Truthy(v) {
		return ""
	}
	return settings.PyStr(v)
}

func (a Agent) Truthy(key string) bool { return settings.Truthy(a.Get(key)) }

func (a Agent) HasSecret(key string) bool { return a.Truthy(key) || a.sealed[key] != "" }

func (a *Agent) Set(key string, v any) {
	delete(a.sealed, key)
	for i := range a.fields {
		if a.fields[i].Key == key {
			a.fields[i].Value = v
			return
		}
	}
	a.fields = append(a.fields, yamlrt.Item{Key: key, Value: v})
}

func (a Agent) clone() Agent {
	out := Agent{fields: append(yamlrt.Map(nil), a.fields...)}
	for k, v := range a.sealed {
		if out.sealed == nil {
			out.sealed = map[string]string{}
		}
		out.sealed[k] = v
	}
	return out
}

type RefusedError struct {
	File   string
	Detail string
	Err    error
}

const notAMap = "it is not a map of sections"

func (e *RefusedError) Error() string {
	return i18n.Render(e.Spec(), i18n.Null)
}

func (e *RefusedError) Unwrap() error { return e.Err }

func (e *RefusedError) Reason() any {
	if e.Detail != "" {
		return e.Detail
	}
	return &i18n.Spec{ID: notAMap}
}

func (e *RefusedError) Spec() *i18n.Spec {
	return &i18n.Spec{ID: "%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
		Params: []i18n.Param{{Key: "file", Value: e.File}, {Key: "error", Value: e.Reason()}}}
}

type Store struct {
	Path         string
	SettingsPath string
	Secrets      *auth.Secrets
	Info         *log.Logger
	Warn         *log.Logger

	mu     sync.Mutex
	cached cache
	warned string
}

type cache struct {
	id     [32]byte
	ok     bool
	agents []Agent
	odd    []any
}

func Open(settingsPath string, secrets *auth.Secrets, info, warn *log.Logger) *Store {
	return &Store{Path: settings.OwnFile(settingsPath, "agents"), SettingsPath: settingsPath, Secrets: secrets, Info: info, Warn: warn}
}

func (s *Store) file() ownfile.File {
	return ownfile.File{Path: s.Path, Private: true, Locked: true, Info: s.Info}
}

func (s *Store) Lock() (func(), bool) { return fileio.StrictLock(s.Path) }

func osReason(err error) string {
	var no syscall.Errno
	if errors.As(err, &no) {
		text := no.Error()
		return strings.ToUpper(text[:1]) + text[1:]
	}
	return err.Error()
}

func (s *Store) refused(err error) *RefusedError {
	detail := osReason(err)
	var bad *ownfile.UnreadableError
	if errors.As(err, &bad) {
		detail = bad.Err.Error()
	}
	return &RefusedError{File: filepath.Base(s.Path), Detail: detail, Err: err}
}

func (s *Store) records() ([]any, bool, error) {
	doc, err := s.file().Read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, s.refused(err)
	}
	return s.listOf(doc.Value)
}

func (s *Store) listOf(v any) ([]any, bool, error) {
	if !settings.Truthy(v) {
		return nil, true, nil
	}
	top, ok := v.(yamlrt.Map)
	if !ok {
		return nil, true, &RefusedError{File: filepath.Base(s.Path)}
	}
	list, _ := top.Get("agents")
	if !settings.Truthy(list) {
		return nil, true, nil
	}
	out, ok := list.([]any)
	if !ok {
		return nil, true, &RefusedError{File: filepath.Base(s.Path)}
	}
	return out, true, nil
}

func (s *Store) legacy() []any {
	doc, err := ownfile.File{Path: s.SettingsPath}.Read()
	if err != nil {
		return nil
	}
	top, _ := doc.Value.(yamlrt.Map)
	v, _ := top.Get("agents")
	list, _ := v.([]any)
	return list
}

func (s *Store) Unmoved() bool {
	if _, err := os.Lstat(s.Path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return len(s.legacy()) > 0
}

func (s *Store) read() (agents []Agent, odd []any, exists bool, err error) {
	list, exists, err := s.records()
	if err != nil {
		return nil, nil, exists, err
	}
	if !exists {
		list = s.legacy()
	}
	id := s.identity(list)
	s.mu.Lock()
	if s.cached.ok && s.cached.id == id {
		c := s.cached
		s.mu.Unlock()
		return cloneAll(c.agents), c.odd, exists, nil
	}
	s.mu.Unlock()
	for _, item := range list {
		rec, ok := item.(yamlrt.Map)
		if !ok || !truthyKeys(rec, "id", "name", "url") {
			odd = append(odd, item)
			continue
		}
		a, err := s.parse(rec)
		if err != nil {
			return nil, nil, exists, &RefusedError{File: filepath.Base(s.Path), Detail: err.Error(), Err: err}
		}
		agents = append(agents, a)
	}
	s.mu.Lock()
	s.cached = cache{id: id, ok: true, agents: cloneAll(agents), odd: odd}
	s.mu.Unlock()
	return agents, odd, exists, nil
}

func (s *Store) identity(list []any) [32]byte {
	body, err := ownfile.Marshal(list)
	if err != nil {
		return [32]byte{}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", s.Secrets.KeyText())
	h.Write(body)
	return [32]byte(h.Sum(nil))
}

func cloneAll(list []Agent) []Agent {
	out := make([]Agent, len(list))
	for i, a := range list {
		out[i] = a.clone()
	}
	return out
}

func truthyKeys(m yamlrt.Map, keys ...string) bool {
	for _, k := range keys {
		v, _ := m.Get(k)
		if !settings.Truthy(v) {
			return false
		}
	}
	return true
}

func (s *Store) Load() ([]Agent, error) {
	agents, _, _, err := s.read()
	return agents, err
}

func (s *Store) Find(id string) (agent *Agent, readable bool) {
	agents, _, _, err := s.read()
	if err != nil {
		return nil, false
	}
	return ByID(agents, id), true
}

func (s *Store) List() []Agent {
	agents, err := s.Load()
	if err != nil {
		s.Note(err)
		return nil
	}
	return agents
}

func (s *Store) Note(err error) {
	text := err.Error()
	var r *RefusedError
	if errors.As(err, &r) {
		text = r.Detail
		if text == "" {
			text = err.Error()
		}
	}
	s.mu.Lock()
	seen := s.warned == text
	s.warned = text
	s.mu.Unlock()
	if !seen && s.Warn != nil {
		s.Warn.Printf("Could not load %s: %s", filepath.Base(s.Path), text)
	}
}

func ByID(agents []Agent, id string) *Agent {
	for i := range agents {
		if v, ok := agents[i].Get("id").(string); ok && v == id {
			return &agents[i]
		}
	}
	return nil
}

func (s *Store) Save(agents []Agent) error {
	_, odd, _, err := s.read()
	if err != nil {
		return err
	}
	list := make([]any, 0, len(agents)+len(odd))
	for _, a := range agents {
		rec, err := s.stored(a)
		if err != nil {
			return s.keyRefused(err)
		}
		list = append(list, rec)
	}
	if err := s.convert(); err != nil {
		return err
	}
	return s.file().Write(yamlrt.Map{{Key: "agents", Value: append(list, odd...)}})
}

func (s *Store) keyRefused(err error) error {
	return &RefusedError{File: s.Secrets.KeySource(), Detail: err.Error(), Err: err}
}

func (s *Store) stored(a Agent) (yamlrt.Map, error) {
	out := slices.DeleteFunc(append(yamlrt.Map(nil), a.fields...), func(it yamlrt.Item) bool { return it.Key == Link && it.Value == "" })
	for i, it := range out {
		if !IsSecret(it.Key) {
			continue
		}
		if token := a.sealed[it.Key]; token != "" {
			out[i].Value = token
			continue
		}
		if !settings.Truthy(it.Value) {
			continue
		}
		token, err := s.Secrets.Encrypt(settings.PyStr(it.Value))
		if err != nil {
			return nil, err
		}
		out[i].Value = token
	}
	return out, nil
}

func (s *Store) convert() error {
	_, err := s.convertLocked()
	return err
}

func (s *Store) SealBeforeMove() (sealed bool, err error) {
	doc, err := s.file().Read()
	if err != nil {
		return false, nil
	}
	if _, plain, err := s.seal(doc.Value); err != nil || !plain {
		return false, err
	}
	return s.Prepare()
}

func (s *Store) convertLocked() (sealed bool, err error) {
	f := s.file()
	doc, err := f.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, s.refused(err)
	}
	value, sealed, err := s.seal(doc.Value)
	if err != nil {
		return false, s.keyRefused(err)
	}
	if doc.Form == ownfile.JSON {
		if !sealed {
			return false, nil
		}
		return true, f.Write(value)
	}
	if doc.Form == ownfile.Blank {
		return false, nil
	}
	if sealed {
		body, err := yamlrt.Marshal(value)
		if err != nil {
			return false, err
		}
		if err := fileio.WriteAtomic(s.Path, body, fileio.Options{Private: true, Locked: true, Logger: s.Info}); err != nil {
			return false, err
		}
	}
	return sealed, f.WriteJSON(value)
}

func (s *Store) seal(v any) (any, bool, error) {
	top, ok := v.(yamlrt.Map)
	if !ok {
		return v, false, nil
	}
	lv, _ := top.Get("agents")
	list, ok := lv.([]any)
	if !ok {
		return v, false, nil
	}
	changed := false
	records := append([]any(nil), list...)
	for i, item := range records {
		rec, ok := item.(yamlrt.Map)
		if !ok {
			continue
		}
		rec = append(yamlrt.Map(nil), rec...)
		for j, it := range rec {
			text := ""
			if settings.Truthy(it.Value) {
				text = settings.PyStr(it.Value)
			}
			if !IsSecret(it.Key) || text == "" || auth.LooksEncrypted(text) {
				continue
			}
			token, err := s.Secrets.Encrypt(text)
			if err != nil {
				return nil, false, err
			}
			rec[j].Value, changed = token, true
		}
		records[i] = rec
	}
	if !changed {
		return v, false, nil
	}
	out := append(yamlrt.Map(nil), top...)
	for i := range out {
		if out[i].Key == "agents" {
			out[i].Value = records
		}
	}
	return out, true, nil
}

func (s *Store) Prepare() (sealed bool, err error) {
	unlock, ok := s.Lock()
	if !ok {
		return false, errors.New("its lock file cannot be used")
	}
	defer unlock()
	agents, _, exists, err := s.read()
	if err != nil {
		return false, err
	}
	if !exists {
		if len(agents) == 0 {
			return false, nil
		}
		if err := s.Save(agents); err != nil {
			return false, err
		}
		if s.Info != nil {
			s.Info.Printf("Migrated %d agent(s) from %s to %s", len(agents), filepath.Base(s.SettingsPath), filepath.Base(s.Path))
		}
		return false, nil
	}
	return s.convertLocked()
}
