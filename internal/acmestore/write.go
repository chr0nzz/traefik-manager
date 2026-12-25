package acmestore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	safeMode = 0o600
	attempts = 3
	lockName = ".acme-store"
)

type Wanted struct {
	Resolver string
	Main     string
}

type Error struct {
	Status  int
	Spec    *i18n.Spec
	Removed int
	Backup  string
	Partial bool
	changed bool
}

func (e *Error) Error() string { return i18n.Render(e.Spec, i18n.Null) }

func storeError(status int, id string, params ...i18n.Param) *Error {
	return &Error{Status: status, Spec: &i18n.Spec{ID: id, Params: params}}
}

func file(name string) i18n.Param   { return i18n.Param{Key: "file", Value: name} }
func detail(text string) i18n.Param { return i18n.Param{Key: "detail", Value: text} }

type Store struct {
	BackupDir string
	Now       func() time.Time
	Zone      *time.Location
	Warn      *log.Logger
	Error     *log.Logger

	sleep       func(time.Duration)
	write       func(f *os.File, p []byte) (int, error)
	truncate    func(f *os.File, n int64) error
	beforeWrite func(path string)
	afterWrite  func(path string)
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) stamp() string {
	zone := s.Zone
	if zone == nil {
		zone = time.Local
	}
	return s.now().In(zone).Format("20060102_150405")
}

func (s *Store) Lock() func() {
	os.MkdirAll(s.BackupDir, 0o777)
	return fileio.Lock(filepath.Join(s.BackupDir, lockName))
}

func (s *Store) Snapshot(path string) ([]byte, error) {
	raw, err := fileio.ReadRegular(path, MaxStoreBytes)
	if err != nil {
		return nil, storeError(500, "Could not read %(file)s: %(detail)s", file(filepath.Base(path)), detail(osText(err)))
	}
	return raw, nil
}

func parseStore(path string, raw []byte) (*Object, error) {
	name := filepath.Base(path)
	if !utf8.Valid(raw) {
		return nil, storeError(500, "%(file)s is not valid UTF-8, nothing was changed", file(name))
	}
	text := settings.PyStrip(string(raw))
	if text == "" {
		return newObject(), nil
	}
	data, err := parseJSON(text)
	if err != nil {
		return nil, storeError(500, "%(file)s is not valid JSON, nothing was changed: %(detail)s", file(name), detail(err.Error()))
	}
	store, ok := data.(*Object)
	if !ok {
		return nil, storeError(500, "%(file)s does not hold a resolver map, nothing was changed", file(name))
	}
	return store, nil
}

func Check(name string, raw []byte) error {
	_, err := parseStore(name, raw)
	return err
}

func textOf(v any) (string, bool) {
	if !truthy(v) {
		return "", true
	}
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return "True", true
	case number:
		return settings.PyStr(settings.FromJSON(jsonNumber(x))), true
	}
	return "", false
}

func Plan(path string, wanted []Wanted, raw []byte) (int, []byte, error) {
	if len(wanted) == 0 {
		return 0, nil, nil
	}
	targets := make(map[Wanted]bool, len(wanted))
	for _, w := range wanted {
		targets[w] = true
	}
	store, err := parseStore(path, raw)
	if err != nil {
		return 0, nil, err
	}
	removed := 0
	for _, resolver := range store.keys {
		block, ok := store.vals[resolver].(*Object)
		if !ok {
			continue
		}
		for _, key := range certKeys {
			list, isList := block.vals[key].([]any)
			if !isList {
				continue
			}
			kept := make([]any, 0, len(list))
			for _, entry := range list {
				if main, ok := mainDomain(entry); ok && targets[Wanted{resolver, main}] {
					removed++
					continue
				}
				kept = append(kept, entry)
			}
			block.vals[key] = kept
			break
		}
	}
	if removed == 0 {
		return 0, nil, nil
	}
	return removed, dumpJSON(store), nil
}

func mainDomain(entry any) (string, bool) {
	cert, ok := entry.(*Object)
	if !ok {
		return "", true
	}
	domain, _ := cert.Get("domain")
	if !truthy(domain) {
		return "", true
	}
	names, ok := domain.(*Object)
	if !ok {
		return "", false
	}
	main, _ := names.Get("main")
	return textOf(main)
}

func (s *Store) Backup(path string, raw []byte, key string) (string, error) {
	if err := os.MkdirAll(s.BackupDir, 0o777); err != nil {
		return "", err
	}
	if key == "" {
		key = filepath.Base(path)
	}
	for range attempts + 2 {
		dest := filepath.Join(s.BackupDir, key+"."+s.stamp()+".bak")
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, safeMode)
		if errors.Is(err, fs.ErrExist) {
			s.waitForNextSecond()
			continue
		}
		if err != nil {
			return "", err
		}
		err = s.writeAll(f, raw)
		if err == nil {
			err = f.Sync()
		}
		if err == nil {
			err = f.Chmod(safeMode)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(dest)
			return "", err
		}
		return dest, nil
	}
	return "", storeError(500, "Could not create a unique backup of %(file)s, nothing was changed", file(key))
}

func (s *Store) waitForNextSecond() {
	now := s.now()
	wait := now.Truncate(time.Second).Add(time.Second + 10*time.Millisecond).Sub(now)
	if s.sleep != nil {
		s.sleep(wait)
		return
	}
	time.Sleep(wait)
}

func (s *Store) writeAll(f *os.File, body []byte) error {
	write := s.write
	if write == nil {
		write = (*os.File).Write
	}
	for len(body) > 0 {
		n, err := write(f, body)
		if err != nil {
			return err
		}
		if n <= 0 {
			return errors.New("the write made no progress")
		}
		body = body[n:]
	}
	return nil
}

func (s *Store) WriteInPlace(path string, body, restore []byte) error {
	var before fs.FileInfo
	if st, err := os.Stat(path); err == nil {
		before = st
	}
	padded := body
	if before != nil && before.Size() > int64(len(body)) {
		padded = append(append(make([]byte, 0, before.Size()), body...), bytes.Repeat([]byte(" "), int(before.Size())-len(body))...)
	}
	if err := s.overwrite(path, padded, int64(len(body)), before); err != nil {
		if restore != nil {
			s.putBack(path, restore)
		}
		return err
	}
	if s.afterWrite != nil {
		s.afterWrite(path)
	}
	return s.verify(path, body, restore)
}

func (s *Store) overwrite(path string, padded []byte, size int64, before fs.FileInfo) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, safeMode)
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return errors.Join(err, fileio.ErrNotRegular)
	}
	if err := s.writeAll(f, padded); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	truncate := s.truncate
	if truncate == nil {
		truncate = (*os.File).Truncate
	}
	if err := truncate(f, size); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if before != nil {
		mode := before.Mode().Perm()
		if mode&0o077 == 0 {
			return nil
		}
		if s.Warn != nil {
			s.Warn.Printf("%s had mode %o, tightening it to 600 so Traefik still reads it", filepath.Base(path), mode)
		}
	}
	return f.Chmod(safeMode)
}

func (s *Store) putBack(path string, raw []byte) {
	if err := s.WriteInPlace(path, raw, nil); err != nil && s.Error != nil {
		s.Error.Printf("Could not put %s back after a failed write", filepath.Base(path))
	}
}

func isJSON(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	text := settings.PyStrip(string(raw))
	if text == "" {
		return true
	}
	_, err := parseJSON(text)
	return err == nil
}

func (s *Store) verify(path string, body, restore []byte) error {
	name := filepath.Base(path)
	got, err := fileio.ReadRegular(path, MaxStoreBytes+int64(len(body)))
	if err != nil {
		return storeError(500, "Could not read %(file)s back after writing: %(detail)s", file(name), detail(osText(err)))
	}
	if bytes.Equal(got, body) {
		return nil
	}
	if isJSON(got) {
		e := storeError(http.StatusConflict, "%(file)s was rewritten by something else while it was being saved. Try again.", file(name))
		e.changed = true
		return e
	}
	if restore != nil {
		s.putBack(path, restore)
	}
	return storeError(500, "%(file)s did not read back as valid JSON after writing, the previous copy was put back", file(name))
}

func (s *Store) Commit(path string, raw, body []byte, key string) (string, error) {
	if s.beforeWrite != nil {
		s.beforeWrite(path)
	}
	now, err := s.Snapshot(path)
	if err != nil {
		return "", err
	}
	if !bytes.Equal(now, raw) {
		e := storeError(http.StatusConflict, "%(file)s changed while it was being edited, most likely Traefik renewing a certificate. "+
			"Nothing was written, try again.", file(filepath.Base(path)))
		e.changed = true
		return "", e
	}
	saved, err := s.Backup(path, raw, key)
	if err != nil {
		return "", err
	}
	return saved, s.WriteInPlace(path, body, raw)
}

func (s *Store) Replace(path string, body []byte, key string) error {
	defer s.Lock()()
	current, err := s.Snapshot(path)
	if err != nil {
		return err
	}
	if _, err := s.Backup(path, current, key); err != nil {
		return err
	}
	return s.WriteInPlace(path, body, current)
}

func (s *Store) apply(path string, wanted []Wanted, raw []byte, key string) (int, string, error) {
	for attempt := 1; ; attempt++ {
		if raw == nil {
			now, err := s.Snapshot(path)
			if err != nil {
				return 0, "", err
			}
			raw = now
		}
		removed, body, err := Plan(path, wanted, raw)
		if err != nil || removed == 0 {
			return 0, "", err
		}
		saved, err := s.Commit(path, raw, body, key)
		if err == nil {
			return removed, saved, nil
		}
		var se *Error
		if !errors.As(err, &se) || !se.changed || attempt == attempts {
			return 0, "", err
		}
		raw = nil
	}
}

func (s *Store) RemoveMany(paths []string, wanted []Wanted) (int, string, error) {
	unlock := s.Lock()
	defer unlock()
	for _, path := range paths {
		if !Writable(path) {
			return 0, "", storeError(http.StatusForbidden, "%(file)s is mounted read only, nothing was changed", file(filepath.Base(path)))
		}
	}
	planned := map[string][]byte{}
	var order []string
	for _, path := range paths {
		raw, err := s.Snapshot(path)
		if err != nil {
			return 0, "", err
		}
		removed, _, err := Plan(path, wanted, raw)
		if err != nil {
			return 0, "", err
		}
		if removed > 0 {
			order = append(order, path)
			planned[path] = raw
		}
	}
	keys := BackupKeys(paths)
	total, saved := 0, ""
	for _, path := range order {
		count, backup, err := s.apply(path, wanted, planned[path], keys[path])
		if err != nil {
			if total > 0 {
				return 0, "", partial(total, filepath.Base(path), err, saved)
			}
			return 0, "", err
		}
		total += count
		if backup != "" {
			saved = backup
		}
	}
	return total, saved, nil
}

func partial(total int, name string, err error, saved string) *Error {
	var why any = OSText(err)
	var se *Error
	if errors.As(err, &se) {
		why = se.Spec
	}
	many := "Removed %(num)d certificates, then stopped at %(file)s: %(detail)s"
	return &Error{Status: 500, Removed: total, Backup: saved, Partial: true, Spec: &i18n.Spec{
		ID: "Removed %(num)d certificate, then stopped at %(file)s: %(detail)s", Plural: &many, N: int64(total),
		Params: []i18n.Param{{Key: "num", Value: int64(total)}, file(name), {Key: "detail", Value: why}}}}
}

var keyChars = regexp.MustCompile(`[^A-Za-z0-9._ -]`)

func qualifiedKey(path, base string) string {
	parent := path[:strings.LastIndexByte(path, '/')+1]
	parent = strings.TrimRight(parent, "/")
	parent = parent[strings.LastIndexByte(parent, '/')+1:]
	if parent == "" || parent == "." {
		return "store-" + base
	}
	return keyChars.ReplaceAllString(parent, "-") + "-" + base
}

func backupKey(path string, all []string) string {
	base := filepath.Base(path)
	var same []string
	seen := map[string]bool{}
	for _, other := range all {
		if filepath.Base(other) == base && !seen[other] {
			seen[other] = true
			same = append(same, other)
		}
	}
	if len(same) <= 1 {
		return base
	}
	key := qualifiedKey(path, base)
	for _, other := range same {
		if other != path && qualifiedKey(other, base) == key {
			sum := sha256.Sum256([]byte(path))
			return hex.EncodeToString(sum[:])[:8] + "-" + base
		}
	}
	return key
}

func BackupKeys(paths []string) map[string]string {
	out := make(map[string]string, len(paths))
	for _, p := range paths {
		out[p] = backupKey(p, paths)
	}
	return out
}
