package crowdsec

import (
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	DecisionsName = "crowdsec-decisions.json"
	AlertsName    = "crowdsec-alerts.json"

	resyncAfter = 3600 * time.Second
	writeEvery  = 300 * time.Second
	staleAfter  = 900
	maxCache    = 256 << 20
)

type Doc struct {
	Print   string
	Limit   *int64
	Items   *Table
	Expires map[string]float64
	Synced  time.Time
	Full    time.Time
	Owner   int64
	Ready   bool
}

type Store interface {
	Lock(name string) func()
	TryLock(name string) (func(), bool)
	Stamp(name string) string
	Read(name string) *Doc
	Write(name string, d *Doc) error
	Drop(name string)
	Owner() int64
}

type entry struct {
	key   string
	value any
	live  bool
}

type Table struct {
	entries []entry
	index   map[string]int
}

func NewTable(size int) *Table {
	return &Table{entries: make([]entry, 0, size), index: make(map[string]int, size)}
}

func (t *Table) Len() int { return len(t.index) }

func (t *Table) Set(key string, v any) {
	if i, ok := t.index[key]; ok {
		t.entries[i].value = v
		return
	}
	t.index[key] = len(t.entries)
	t.entries = append(t.entries, entry{key: key, value: v, live: true})
}

func (t *Table) Has(key string) bool { _, ok := t.index[key]; return ok }

func (t *Table) Delete(key string) bool {
	i, ok := t.index[key]
	if ok {
		t.entries[i] = entry{}
		delete(t.index, key)
	}
	return ok
}

func (t *Table) Each(f func(key string, v any)) {
	for _, e := range t.entries {
		if e.live {
			f(e.key, e.value)
		}
	}
}

func (t *Table) Clone() *Table {
	out := NewTable(t.Len())
	t.Each(out.Set)
	return out
}

type Files struct{ Dir string }

func (f Files) path(name string) string { return filepath.Join(f.Dir, name) }

func (f Files) Lock(name string) func()            { return fileio.Lock(f.path(name)) }
func (f Files) TryLock(name string) (func(), bool) { return fileio.TryLock(f.path(name)) }
func (f Files) Drop(name string)                   { os.Remove(f.path(name)) }
func (f Files) Owner() int64                       { return int64(os.Getpid()) }

func (f Files) Stamp(name string) string {
	st, err := os.Stat(f.path(name))
	if err != nil {
		return ""
	}
	inode := uint64(0)
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		inode = s.Ino
	}
	return strconv.FormatUint(inode, 10) + "/" + strconv.FormatInt(st.ModTime().UnixNano(), 10) + "/" + strconv.FormatInt(st.Size(), 10)
}

func epoch(v any) (time.Time, bool) {
	if !settings.Truthy(v) {
		return moment(0), true
	}
	f, ok := number(v)
	if !ok || math.Abs(f) > 253402300799 {
		return time.Time{}, false
	}
	return moment(f), true
}

func (f Files) Read(name string) *Doc {
	raw, err := fileio.ReadRegular(f.path(name), maxCache)
	if err != nil {
		return nil
	}
	v, err := pyjson.Loads(raw)
	if err != nil {
		return nil
	}
	m, _ := v.(yamlrt.Map)
	items, isMap := get(m, "items").(yamlrt.Map)
	print, isText := get(m, "fp").(string)
	synced, ok := epoch(get(m, "synced"))
	if !isMap || !isText || !ok {
		return nil
	}
	d := &Doc{Print: print, Items: NewTable(len(items)), Expires: map[string]float64{}, Synced: synced, Ready: true}
	for _, it := range items {
		d.Items.Set(it.Key, it.Value)
	}
	if expires, ok := get(m, "expires").(yamlrt.Map); ok {
		for _, it := range expires {
			if at, ok := number(it.Value); ok {
				d.Expires[it.Key] = at
			}
		}
	}
	if full, ok := number(get(m, "full_synced")); ok && full > 0 && full <= 253402300799 {
		d.Full = moment(full)
	}
	if limit, ok := number(get(m, "limit")); ok && limit == math.Trunc(limit) && math.Abs(limit) < 1<<53 {
		n := int64(limit)
		d.Limit = &n
	}
	d.Owner, _ = get(m, "owner").(int64)
	return d
}

func (f Files) Write(name string, d *Doc) error {
	b := make([]byte, 0, 1<<16)
	head := yamlrt.Map{{Key: "fp", Value: d.Print}, {Key: "synced", Value: seconds(d.Synced)}, {Key: "owner", Value: d.Owner}}
	b, err := AppendJSON(b, head, false)
	if err != nil {
		return err
	}
	b = append(b[:len(b)-1], `,"items":{`...)
	first := true
	d.Items.Each(func(key string, v any) {
		if err != nil {
			return
		}
		if !first {
			b = append(b, ',')
		}
		first = false
		if b, err = AppendJSON(b, key, false); err == nil {
			b, err = AppendJSON(append(b, ':'), v, false)
		}
	})
	if err != nil {
		return err
	}
	b = append(b, '}')
	tail := yamlrt.Map{}
	if !d.Full.IsZero() {
		tail = append(tail, yamlrt.Item{Key: "full_synced", Value: seconds(d.Full)})
	}
	if d.Expires != nil {
		expires := yamlrt.Map{}
		d.Items.Each(func(key string, _ any) {
			if at, ok := d.Expires[key]; ok {
				expires = append(expires, yamlrt.Item{Key: key, Value: at})
			}
		})
		tail = append(tail, yamlrt.Item{Key: "expires", Value: expires})
	}
	if d.Limit != nil {
		tail = append(tail, yamlrt.Item{Key: "limit", Value: *d.Limit})
	}
	for _, it := range tail {
		if b, err = AppendJSON(append(b, `,"`+it.Key+`":`...), it.Value, false); err != nil {
			return err
		}
	}
	return fileio.WriteAtomic(f.path(name), append(b, '}'), fileio.Options{Private: true})
}

func (d *Doc) age(now time.Time) int64 { return int64(now.Sub(d.Synced).Seconds()) }

func (d *Doc) resyncDue(now time.Time) bool { return d.Full.IsZero() || now.Sub(d.Full) > resyncAfter }

func (q *Query) writeDue(d *Doc, now time.Time, changed bool) bool {
	return q.Agent != nil || changed || !d.Ready || now.Sub(d.Synced) >= writeEvery
}

func (q *Query) fresh(d *Doc, now time.Time) bool {
	return d.Ready && d.Owner != q.Store.Owner() && now.Sub(d.Synced) < q.Fresh
}

func (q *Query) read(name, print string, limit *int64) *Doc {
	d := q.Store.Read(name)
	if d == nil || d.Print != print || (limit != nil && (d.Limit == nil || *d.Limit != *limit)) {
		return &Doc{Print: print, Limit: limit, Items: NewTable(0), Expires: map[string]float64{}}
	}
	return d
}

func (q *Query) save(name string, d *Doc, warn *log.Logger) bool {
	if err := q.Store.Write(name, d); err != nil {
		warn.Printf("CrowdSec cache write failed: %s", plainError(err))
		return false
	}
	return true
}

func plainError(err error) string {
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Err.Error()
	}
	return err.Error()
}

type Stale struct {
	Age    int64
	Reason any
}

func staleOf(d *Doc, now time.Time, err error) *Stale {
	age := d.age(now)
	if age < staleAfter {
		return nil
	}
	var gone *Unavailable
	if errors.As(err, &gone) && gone.Spec != nil {
		return &Stale{Age: age, Reason: gone.Spec}
	}
	return &Stale{Age: age, Reason: err.Error()}
}
