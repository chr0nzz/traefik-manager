package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyHash    string     `json:"key_hash"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type keyStore struct {
	mu           sync.RWMutex
	saveMu       sync.Mutex
	path         string
	keys         []APIKey
	broken       error
	waiting      atomic.Bool
	tried        time.Time
	lastUsedSave time.Time
}

const keyFileRetry = 3 * time.Second

var errNoSuchKey = errors.New("key not found")

type keysUnreadable struct{ reason error }

func (e keysUnreadable) Error() string { return e.reason.Error() }

func newKeyStore(dir string) *keyStore {
	ks := &keyStore{
		path: filepath.Join(dir, "api_keys.json"),
		keys: []APIKey{},
	}
	ks.load(ks.read)
	return ks
}

func (ks *keyStore) load(read func() ([]APIKey, error)) {
	ks.tried = time.Now()
	keys, err := read()
	if err != nil {
		ks.waiting.Store(true)
		if ks.broken == nil || ks.broken.Error() != err.Error() {
			log.Printf("keys: %s cannot be read (%v). Only the main key works and keys cannot be changed until the agent can read it", ks.path, err)
		}
		ks.broken = err
		return
	}
	if ks.broken != nil {
		log.Printf("keys: %s can be read again", ks.path)
	}
	ks.broken = nil
	ks.mu.Lock()
	ks.keys = keys
	ks.mu.Unlock()
	ks.waiting.Store(false)
}

func (ks *keyStore) readWhole() ([]APIKey, error) {
	keys := []APIKey{}
	data, err := os.ReadFile(ks.path)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, fmt.Errorf("it is not valid JSON: %w", err)
	}
	return keys, nil
}

func (ks *keyStore) retry() bool {
	ks.saveMu.Lock()
	defer ks.saveMu.Unlock()
	if ks.broken != nil && time.Since(ks.tried) >= keyFileRetry {
		ks.load(ks.readWhole)
	}
	return ks.broken == nil
}

func (ks *keyStore) read() ([]APIKey, error) {
	keys := []APIKey{}
	data, err := os.ReadFile(ks.path)
	if errors.Is(err, fs.ErrNotExist) {
		return keys, nil
	}
	if err != nil {
		return nil, err
	}
	if bad := json.Unmarshal(data, &keys); bad != nil {
		aside := fmt.Sprintf("%s.corrupt-%d", ks.path, time.Now().Unix())
		if err := os.Rename(ks.path, aside); err != nil {
			return nil, fmt.Errorf("it is not valid JSON and cannot be moved aside: %w", err)
		}
		log.Printf("keys: %s is not valid JSON, moved it to %s and started without extra keys: %v", ks.path, aside, bad)
		return []APIKey{}, nil
	}
	return keys, nil
}

func (ks *keyStore) ready() error {
	if ks.broken != nil {
		ks.load(ks.read)
	}
	if ks.broken != nil {
		return keysUnreadable{ks.broken}
	}
	return nil
}

func (ks *keyStore) current() []APIKey {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	return slices.Clone(ks.keys)
}

func (ks *keyStore) write(keys []APIKey) error {
	if keys == nil {
		keys = []APIKey{}
	}
	if err := os.MkdirAll(filepath.Dir(ks.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(ks.path, data, 0o600)
}

func (ks *keyStore) saveLastUsed() {
	ks.saveMu.Lock()
	defer ks.saveMu.Unlock()
	if ks.broken == nil {
		_ = ks.write(ks.current())
	}
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return writeFileInPlace(path, data, mode)
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	serr := tmp.Sync()
	cerr := tmp.Chmod(mode)
	xerr := tmp.Close()
	if werr != nil || serr != nil || cerr != nil || xerr != nil {
		os.Remove(name)
		return writeFileInPlace(path, data, mode)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return writeFileInPlace(path, data, mode)
	}
	return nil
}

func writeFileInPlace(path string, data []byte, mode os.FileMode) error {
	fh, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, mode)
	if err != nil {
		return err
	}
	defer fh.Close()
	if _, err := fh.Write(data); err != nil {
		return err
	}
	if err := fh.Truncate(int64(len(data))); err != nil {
		return err
	}
	if err := fh.Sync(); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func (ks *keyStore) validate(key string) bool {
	waiting := ks.waiting.Load()
	return ks.known(key) || waiting && ks.retry() && ks.known(key)
}

func (ks *keyStore) known(key string) bool {
	hash := hashKey(key)
	ks.mu.Lock()
	defer ks.mu.Unlock()
	for i, k := range ks.keys {
		if subtle.ConstantTimeCompare([]byte(k.KeyHash), []byte(hash)) == 1 {
			now := time.Now().UTC()
			ks.keys[i].LastUsedAt = &now
			if now.Sub(ks.lastUsedSave) > time.Minute {
				ks.lastUsedSave = now
				go ks.saveLastUsed()
			}
			return true
		}
	}
	return false
}

func (ks *keyStore) list() ([]map[string]any, error) {
	ks.saveMu.Lock()
	defer ks.saveMu.Unlock()
	if err := ks.ready(); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, k := range ks.current() {
		m := map[string]any{
			"id":         k.ID,
			"name":       k.Name,
			"created_at": k.CreatedAt,
		}
		if k.LastUsedAt != nil {
			m["last_used_at"] = k.LastUsedAt
		}
		out = append(out, m)
	}
	return out, nil
}

func (ks *keyStore) create(name string) (string, string, error) {
	raw := make([]byte, 40)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	id, rawKey := hex.EncodeToString(raw[:8]), hex.EncodeToString(raw[8:])
	k := APIKey{ID: id, Name: name, KeyHash: hashKey(rawKey), CreatedAt: time.Now().UTC()}
	ks.saveMu.Lock()
	defer ks.saveMu.Unlock()
	if err := ks.ready(); err != nil {
		return "", "", err
	}
	if err := ks.write(append(ks.current(), k)); err != nil {
		return "", "", err
	}
	ks.mu.Lock()
	ks.keys = append(ks.keys, k)
	ks.mu.Unlock()
	return id, rawKey, nil
}

func (ks *keyStore) delete(id string) error {
	ks.saveMu.Lock()
	defer ks.saveMu.Unlock()
	if err := ks.ready(); err != nil {
		return err
	}
	same := func(k APIKey) bool { return k.ID == id }
	keys := ks.current()
	if !slices.ContainsFunc(keys, same) {
		return errNoSuchKey
	}
	if err := ks.write(slices.DeleteFunc(keys, same)); err != nil {
		return err
	}
	ks.mu.Lock()
	ks.keys = slices.DeleteFunc(ks.keys, same)
	ks.mu.Unlock()
	return nil
}

func keysFailed(w http.ResponseWriter, err error) bool {
	var unreadable keysUnreadable
	if !errors.As(err, &unreadable) {
		return false
	}
	jsonErrorCode(w, "keys_unreadable", map[string]any{"detail": err.Error()}, "the agent cannot read its API key file, nothing was changed: "+err.Error(), http.StatusServiceUnavailable)
	return true
}

func mainKeyOnly(w http.ResponseWriter, r *http.Request) bool {
	if main, _ := r.Context().Value(mainKeyUsed).(bool); main {
		return true
	}
	jsonErrorCode(w, "main_key_required", nil, "Only the main key of this agent (TMA_API_KEY) can create or delete API keys. This request used an extra key.", http.StatusForbidden)
	return false
}

func (a *App) keysListHandler(w http.ResponseWriter, r *http.Request) {
	keys, err := a.keys.list()
	if keysFailed(w, err) {
		return
	}
	jsonOK(w, map[string]any{"keys": keys})
}

func (a *App) keysCreateHandler(w http.ResponseWriter, r *http.Request) {
	if !mainKeyOnly(w, r) {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	name := strings.TrimSpace(body.Name)
	if name == "" {
		jsonErrorCode(w, "name_required", nil, "name is required", http.StatusBadRequest)
		return
	}
	id, rawKey, err := a.keys.create(name)
	if keysFailed(w, err) {
		return
	}
	if err != nil {
		jsonErrorCode(w, "key_create_failed", map[string]any{"detail": err.Error()}, "failed to create key: "+err.Error(), http.StatusInternalServerError)
		return
	}
	jsonOK(w, map[string]any{"ok": true, "id": id, "name": name, "key": rawKey})
}

func (a *App) keysDeleteHandler(w http.ResponseWriter, r *http.Request, id string) {
	if !mainKeyOnly(w, r) {
		return
	}
	err := a.keys.delete(id)
	switch {
	case keysFailed(w, err):
	case errors.Is(err, errNoSuchKey):
		jsonErrorCode(w, "key_not_found", nil, "key not found", http.StatusNotFound)
	case err != nil:
		jsonErrorCode(w, "delete_failed", map[string]any{"detail": err.Error()}, "delete failed: "+err.Error(), http.StatusInternalServerError)
	default:
		jsonOK(w, map[string]any{"ok": true})
	}
}
