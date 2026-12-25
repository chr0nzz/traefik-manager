package auth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	RateStoreFile    = ".rate_limits.json"
	rateStoreMaxKeys = 10000
	rateStoreMaxSize = 8 << 20
)

type rateEntry struct {
	count   int64
	expires float64
}

type RateStore struct {
	ConfigDir string
	Logger    *log.Logger
	Now       func() time.Time

	mu     sync.Mutex
	failed bool
	memory map[string]rateEntry
	seq    uint64
}

func (r *RateStore) path() string {
	return filepath.Join(r.ConfigDir, RateStoreFile)
}

func (r *RateStore) now() float64 {
	t := time.Now()
	if r.Now != nil {
		t = r.Now()
	}
	return float64(t.UnixNano()) / 1e9
}

func (r *RateStore) logf(format string, args ...any) {
	if r.Logger != nil {
		r.Logger.Printf(format, args...)
	}
}

func (r *RateStore) read() (map[string]rateEntry, error) {
	f, err := os.Open(r.path())
	if os.IsNotExist(err) {
		return map[string]rateEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, rateStoreMaxSize+1))
	if err != nil {
		return nil, err
	}
	out := map[string]rateEntry{}
	if len(raw) > rateStoreMaxSize {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var data map[string]any
	if dec.Decode(&data) != nil {
		return out, nil
	}
	now := r.now()
	for k, v := range data {
		list, ok := v.([]any)
		if !ok || len(list) < 2 {
			continue
		}
		count, ok1 := pyInt(list[0])
		expires, ok2 := pyFloatValue(list[1])
		if !ok1 || !ok2 || math.IsNaN(expires) || math.IsInf(expires, 0) {
			continue
		}
		if expires > now {
			out[k] = rateEntry{count, expires}
		}
	}
	return out, nil
}

func pyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n, true
		}
		if f, err := x.Float64(); err == nil && !math.IsInf(f, 0) && math.Abs(f) < 1<<62 {
			return int64(f), true
		}
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(strings.ReplaceAll(x, "_", "")), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func pyFloatValue(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

var rateKeptKey = regexp.MustCompile(`^LIMITER/(account/(login|otp)-failures|traefik-restart/all/(host|agent/[^/]+))/\d+/\d+/[a-z]+$`)

var rateStoreMaxKept = 200

func rateKeyKept(k string) bool {
	return rateKeptKey.MatchString(k)
}

func (r *RateStore) write(data map[string]rateEntry) error {
	if len(data) > rateStoreMaxKeys {
		less := func(keys []string) func(i, j int) bool {
			return func(i, j int) bool {
				a, b := data[keys[i]], data[keys[j]]
				if a.count != b.count {
					return a.count < b.count
				}
				return a.expires < b.expires
			}
		}
		var kept, keys []string
		for k := range data {
			if rateKeyKept(k) {
				kept = append(kept, k)
			} else {
				keys = append(keys, k)
			}
		}
		sort.SliceStable(kept, less(kept))
		sort.SliceStable(keys, less(keys))
		keep := map[string]rateEntry{}
		for _, k := range kept[max(0, len(kept)-rateStoreMaxKept):] {
			keep[k] = data[k]
		}
		room := max(0, rateStoreMaxKeys-len(keep))
		for _, k := range keys[max(0, len(keys)-room):] {
			keep[k] = data[k]
		}
		data = keep
	}
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		e := data[k]
		ex, err := pyFloat(e.expires)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, ":[%d,%s]", e.count, ex)
	}
	b.WriteByte('}')
	path := r.path()
	r.seq++
	tmp := fmt.Sprintf("%s.tmp.%d.go%d", path, os.Getpid(), r.seq)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(b.Bytes())
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		os.Remove(tmp)
	}
	return werr
}

func (r *RateStore) shared(locked bool, op func() error, fallback func()) {
	var err error
	if locked {
		unlock := fileio.Lock(r.path())
		err = op()
		unlock()
	} else {
		err = op()
	}
	if err != nil {
		if !r.failed {
			r.failed = true
			r.logf("Rate limits are counted per worker until %s is writable: %v", r.path(), err)
		}
		fallback()
		return
	}
	if r.failed {
		r.failed = false
		r.logf("Rate limits are shared between workers again")
	}
}

func (r *RateStore) mem() map[string]rateEntry {
	if r.memory == nil {
		r.memory = map[string]rateEntry{}
	}
	now := r.now()
	for k, e := range r.memory {
		if e.expires <= now {
			delete(r.memory, k)
		}
	}
	return r.memory
}

func (r *RateStore) Incr(key string, expiry time.Duration, amount int64) int64 {
	count, _ := r.IncrExpires(key, expiry, amount)
	return count
}

func (r *RateStore) IncrExpires(key string, expiry time.Duration, amount int64) (int64, float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result int64
	var expires float64
	r.shared(true, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		e, ok := data[key]
		if !ok {
			e = rateEntry{0, r.now() + expiry.Seconds()}
		}
		if amount < 0 {
			e.count = max(0, e.count+amount)
		} else {
			e.count += amount
		}
		data[key] = e
		if err := r.write(data); err != nil {
			return err
		}
		result, expires = e.count, e.expires
		return nil
	}, func() {
		m := r.mem()
		e, ok := m[key]
		if !ok {
			e = rateEntry{0, r.now() + expiry.Seconds()}
		}
		e.count = max(0, e.count+amount)
		m[key] = e
		result, expires = e.count, e.expires
	})
	return result, expires
}

func (r *RateStore) GiveBack(key string, expires float64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result bool
	r.shared(true, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		e, ok := data[key]
		if !ok || e.expires != expires || e.count <= 0 {
			result = false
			return nil
		}
		e.count--
		data[key] = e
		if err := r.write(data); err != nil {
			return err
		}
		result = true
		return nil
	}, func() {
		m := r.mem()
		e, ok := m[key]
		if !ok || e.count <= 0 || e.expires != expires {
			result = false
			return
		}
		e.count--
		m[key] = e
		result = true
	})
	return result
}

func (r *RateStore) Release(key string, expires float64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	var result bool
	r.shared(true, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		e, ok := data[key]
		if !ok || e.expires != expires || e.count <= 0 {
			return nil
		}
		e.count--
		if e.count == 0 {
			delete(data, key)
		} else {
			data[key] = e
		}
		if len(data) == 0 {
			if err := os.Remove(r.path()); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else if err := r.write(data); err != nil {
			return err
		}
		result = true
		return nil
	}, func() {
		m := r.mem()
		e, ok := m[key]
		if !ok || e.count <= 0 || e.expires != expires {
			return
		}
		e.count--
		if e.count == 0 {
			delete(m, key)
		} else {
			m[key] = e
		}
		result = true
	})
	return result
}

func (r *RateStore) Get(key string) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed {
		return r.mem()[key].count
	}
	var result int64
	r.shared(false, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		result = data[key].count
		return nil
	}, func() { result = r.mem()[key].count })
	return result
}

func (r *RateStore) GetExpiry(key string) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	memExpiry := func() float64 {
		if e, ok := r.mem()[key]; ok {
			return e.expires
		}
		return r.now()
	}
	if r.failed {
		return memExpiry()
	}
	var result float64
	r.shared(false, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		if e, ok := data[key]; ok {
			result = e.expires
		} else {
			result = r.now()
		}
		return nil
	}, func() { result = memExpiry() })
	return result
}

func (r *RateStore) Clear(key string) {
	r.clear(key, true)
}

func (r *RateStore) ClearPrefix(prefix string) {
	r.clear(prefix, false)
}

func (r *RateStore) clear(prefix string, exact bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	match := func(k string) bool {
		if exact {
			return k == prefix
		}
		return strings.HasPrefix(k, prefix)
	}
	for k := range r.mem() {
		if match(k) {
			delete(r.memory, k)
		}
	}
	r.shared(true, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		changed := false
		for k := range data {
			if match(k) {
				delete(data, k)
				changed = true
			}
		}
		if changed {
			return r.write(data)
		}
		return nil
	}, func() {})
}

func (r *RateStore) Reset() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memory = nil
	var n int
	r.shared(true, func() error {
		data, err := r.read()
		if err != nil {
			return err
		}
		if err := r.write(map[string]rateEntry{}); err != nil {
			return err
		}
		n = len(data)
		return nil
	}, func() { n = 0 })
	return n
}
