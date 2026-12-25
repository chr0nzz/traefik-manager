package agentrole

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

const (
	keyFile        = "api_keys.json"
	maxKeyFile     = 8 << 20
	usedSavedEvery = time.Minute
)

var (
	errKeysTooLarge = errors.New("the key file would be too large")
	errNoSuchKey    = errors.New("key not found")
)

type unreadableKeys struct{ reason error }

func (e unreadableKeys) Error() string { return e.reason.Error() }

type apiKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyHash    string     `json:"key_hash"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type keyStore struct {
	path  string
	app   *App
	write func(path string, data []byte) error

	fileMu  sync.Mutex
	broken  error
	usedErr bool

	mu        sync.Mutex
	keys      []apiKey
	usedSaved time.Time
}

func openKeys(dir string, a *App) *keyStore {
	s := &keyStore{path: filepath.Join(dir, keyFile), app: a, write: writeKeyFile}
	s.load()
	return s
}

func hashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (s *keyStore) load() {
	keys, err := s.read()
	if err != nil {
		if s.broken == nil || s.broken.Error() != err.Error() {
			s.app.failed("storage", "The API key file %s cannot be read (%v). Only the main key works and keys cannot be changed until the agent can read it", s.path, err)
		}
		s.broken = err
		return
	}
	s.broken = nil
	s.mu.Lock()
	s.keys = keys
	s.mu.Unlock()
}

func (s *keyStore) read() ([]apiKey, error) {
	data, err := fileio.ReadRegular(s.path, fileio.MaxStateRead)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var keys []apiKey
	if bad := json.Unmarshal(data, &keys); bad != nil {
		aside, err := moveAside(s.path)
		if err != nil {
			return nil, fmt.Errorf("it is not valid JSON and cannot be moved aside: %w", err)
		}
		s.app.failed("storage", "The API key file %s is not valid JSON (%v). It was moved to %s and the agent started without extra keys", s.path, bad, aside)
		return nil, nil
	}
	return keys, nil
}

func moveAside(path string) (string, error) {
	base := fmt.Sprintf("%s.corrupt-%d", path, time.Now().Unix())
	for i, aside := 0, base; ; i++ {
		if i > 0 {
			aside = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := os.Lstat(aside); err == nil && i < 100 {
			continue
		}
		return aside, os.Rename(path, aside)
	}
}

func writeKeyFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	real := pypath.Realpath(path)
	err := fileio.WriteAtomic(real, data, fileio.Options{Private: true, KeepOwner: true})
	for _, e := range []error{os.ErrPermission, syscall.EROFS, syscall.EBUSY, syscall.EXDEV, fileio.ErrOwner} {
		if errors.Is(err, e) {
			if inPlace := overwriteKeyFile(real, data); inPlace == nil {
				return nil
			}
			return err
		}
	}
	return err
}

func overwriteKeyFile(path string, data []byte) error {
	old, err := fileio.ReadRegularNoFollow(path, fileio.MaxStateRead)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	put := func(b []byte) error {
		if _, err := f.WriteAt(b, 0); err != nil {
			return err
		}
		if err := f.Truncate(int64(len(b))); err != nil {
			return err
		}
		return f.Sync()
	}
	if err := put(data); err != nil {
		put(old)
		return err
	}
	f.Chmod(fileio.SecretMode)
	return nil
}

func (s *keyStore) save(keys []apiKey) error {
	if keys == nil {
		keys = []apiKey{}
	}
	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	return s.write(s.path, data)
}

func (s *keyStore) current() []apiKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.keys)
}

func (s *keyStore) ready() error {
	if s.broken != nil {
		s.load()
	}
	if s.broken != nil {
		return unreadableKeys{s.broken}
	}
	return nil
}

func (s *keyStore) valid(key string) bool {
	hash := []byte(hashKey(key))
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.keys {
		if subtle.ConstantTimeCompare([]byte(s.keys[i].KeyHash), hash) != 1 {
			continue
		}
		now := time.Now().UTC()
		s.keys[i].LastUsedAt = &now
		if now.Sub(s.usedSaved) > usedSavedEvery {
			s.usedSaved = now
			s.app.background(func(context.Context) { s.saveUsed() })
		}
		return true
	}
	return false
}

func (s *keyStore) saveUsed() {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if s.broken != nil {
		return
	}
	err := s.save(s.current())
	if err != nil && !s.usedErr {
		s.app.log.Printf("keys: the last use of the API keys cannot be stored: %v", err)
	}
	s.usedErr = err != nil
}

func (s *keyStore) list() ([]apiKey, error) {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if err := s.ready(); err != nil {
		return nil, err
	}
	return s.current(), nil
}

func (s *keyStore) create(name string) (id, key string, err error) {
	raw := make([]byte, 40)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	id, key = hex.EncodeToString(raw[:8]), hex.EncodeToString(raw[8:])
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if err := s.ready(); err != nil {
		return "", "", err
	}
	added := apiKey{ID: id, Name: name, KeyHash: hashKey(key), CreatedAt: time.Now().UTC()}
	next := append(s.current(), added)
	size := 0
	for _, k := range next {
		size += 6*len(k.Name) + 512
	}
	if size > maxKeyFile {
		return "", "", errKeysTooLarge
	}
	if err := s.save(next); err != nil {
		return "", "", err
	}
	s.mu.Lock()
	s.keys = append(s.keys, added)
	s.mu.Unlock()
	return id, key, nil
}

func (s *keyStore) delete(id string) error {
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	if err := s.ready(); err != nil {
		return err
	}
	drop := func(keys []apiKey) []apiKey {
		return slices.DeleteFunc(slices.Clone(keys), func(k apiKey) bool { return k.ID == id })
	}
	now := s.current()
	next := drop(now)
	if len(next) == len(now) {
		return errNoSuchKey
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.mu.Lock()
	s.keys = drop(s.keys)
	s.mu.Unlock()
	return nil
}

func keysFailed(w http.ResponseWriter, err error) bool {
	var unreadable unreadableKeys
	if !errors.As(err, &unreadable) {
		return false
	}
	fail(w, http.StatusServiceUnavailable, "keys_unreadable", detail(err), "the agent cannot read its API key file, nothing was changed: "+err.Error())
	return true
}

func (a *App) listKeys(w http.ResponseWriter, c *call) {
	keys, err := a.keys.list()
	if keysFailed(w, err) {
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		row := map[string]any{"id": k.ID, "name": k.Name, "created_at": k.CreatedAt}
		if k.LastUsedAt != nil {
			row["last_used_at"] = k.LastUsedAt
		}
		out = append(out, row)
	}
	reply(w, map[string]any{"keys": out})
}

func (a *App) createKey(w http.ResponseWriter, c *call) {
	var body struct {
		Name string `json:"name"`
	}
	readJSON(c, &body)
	name := strings.TrimSpace(body.Name)
	if name == "" {
		fail(w, http.StatusBadRequest, "name_required", nil, "name is required")
		return
	}
	id, key, err := a.keys.create(name)
	if keysFailed(w, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "key_create_failed", detail(err), "failed to create key: "+err.Error())
		return
	}
	reply(w, map[string]any{"ok": true, "id": id, "name": name, "key": key})
}

func (a *App) deleteKey(w http.ResponseWriter, c *call) {
	err := a.keys.delete(c.Arg)
	switch {
	case keysFailed(w, err):
	case errors.Is(err, errNoSuchKey):
		fail(w, http.StatusNotFound, "key_not_found", nil, "key not found")
	case err != nil:
		fail(w, http.StatusInternalServerError, "key_delete_failed", detail(err), "the key still works, it could not be deleted: "+err.Error())
	default:
		reply(w, map[string]any{"ok": true})
	}
}
