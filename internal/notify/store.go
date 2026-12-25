package notify

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	MaxEntries   = 200
	DedupeWindow = 8
	tsLayout     = "2006-01-02 15:04:05"
)

type Store struct {
	Path     string
	Settings *settings.Store
	Catalogs *i18n.Catalogs
	Sender   *Sender
	Info     *log.Logger
	Warn     *log.Logger
	Now      func() time.Time
	Async    func(func())

	flushing sync.Mutex
	sending  atomic.Int64

	mu    sync.Mutex
	stuck bool
	old   bool
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) warnf(format string, args ...any) {
	if s.Warn != nil {
		s.Warn.Printf(format, args...)
	}
}

func (s *Store) lock() func() {
	s.mu.Lock()
	unlock := fileio.Lock(s.Path)
	return func() {
		unlock()
		s.mu.Unlock()
	}
}

var tsRe = regexp.MustCompile(`^([0-9]{4})-([0-9]{1,2})-([0-9]{1,2}) ([0-9]{1,2}):([0-9]{1,2}):([0-9]{1,2})$`)

func parseTS(v any) (time.Time, bool) {
	str, ok := v.(string)
	if !ok {
		str = settings.PyStr(v)
	}
	m := tsRe.FindStringSubmatch(str)
	if m == nil {
		return time.Time{}, false
	}
	n := make([]int, 7)
	for i := 1; i <= 6; i++ {
		n[i], _ = strconv.Atoi(m[i])
	}
	if n[2] < 1 || n[2] > 12 || n[3] < 1 || n[3] > 31 || n[4] > 23 || n[5] > 59 || n[6] > 61 {
		return time.Time{}, false
	}
	t := time.Date(n[1], time.Month(n[2]), n[3], n[4], n[5], min(n[6], 59), 0, time.Local)
	if t.Day() != n[3] {
		return time.Time{}, false
	}
	return t, true
}

func asInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func get(m yamlrt.Map, k string) any {
	v, _ := m.Get(k)
	return v
}

func set(m yamlrt.Map, k string, v any) yamlrt.Map {
	for i := range m {
		if m[i].Key == k {
			m[i].Value = v
			return m
		}
	}
	return append(m, yamlrt.Item{Key: k, Value: v})
}

func backfill(entries []yamlrt.Map) []yamlrt.Map {
	next := int64(0)
	for _, e := range entries {
		if id, ok := asInt(get(e, "id")); ok && id > 0 && id > next {
			next = id
		}
	}
	next++
	for i, e := range entries {
		if id, ok := asInt(get(e, "id")); !ok || id <= 0 {
			entries[i] = set(e, "id", next)
			next++
		}
		if _, ok := asInt(get(entries[i], "at")); !ok {
			at := int64(0)
			if t, ok := parseTS(get(entries[i], "ts")); ok {
				at = t.Unix()
			}
			entries[i] = set(entries[i], "at", at)
		}
	}
	return entries
}

func (s *Store) counterPath() string { return s.Path + ".next_id" }

func (s *Store) readCounter() int64 {
	b, err := os.ReadFile(s.counterPath())
	if err != nil {
		return 0
	}
	t := settings.PyStrip(string(b))
	if t == "" {
		t = "0"
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(t, "_", ""), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (s *Store) writeCounter(next int64) {
	path := s.counterPath()
	data := []byte(strconv.FormatInt(next, 10))
	tmp := fmt.Sprintf("%s.tmp.%d", path, os.Getpid())
	err := writeNew(tmp, data)
	if err == nil {
		err = os.Rename(tmp, path)
	}
	os.Remove(tmp)
	if err != nil {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			s.warnf("Failed to persist the notification id counter")
		}
	}
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func (s *Store) file() ownfile.File {
	return ownfile.File{Path: s.Path, Locked: true, Info: s.Info}
}

func (s *Store) readState() ([]yamlrt.Map, int64) {
	s.stuck, s.old = false, false
	doc, err := s.file().Read()
	var unreadable *ownfile.UnreadableError
	switch {
	case err == nil:
		switch doc.Value.(type) {
		case nil, yamlrt.Map, []any:
			s.old = doc.Form == ownfile.YAML || doc.Form == ownfile.Edited
		default:
			s.keepUnreadable()
		}
	case errors.As(err, &unreadable):
		s.keepUnreadable()
	case errors.Is(err, fs.ErrNotExist):
	default:
		s.warnf("The notifications file %s cannot be read; it is left as it is and not written over", s.Path)
		s.stuck = true
	}
	var raw []any
	switch x := doc.Value.(type) {
	case yamlrt.Map:
		if items, ok := x.Get("items"); ok && settings.Truthy(items) {
			raw, _ = items.([]any)
		}
	case []any:
		raw = x
	}
	var entries []yamlrt.Map
	for _, e := range raw {
		if m, ok := e.(yamlrt.Map); ok {
			entries = append(entries, m)
		}
	}
	entries = backfill(entries)
	highest := int64(0)
	for _, e := range entries {
		if id, _ := asInt(get(e, "id")); id > highest {
			highest = id
		}
	}
	return entries, max(s.readCounter(), highest+1)
}

func (s *Store) keepUnreadable() {
	stem := fmt.Sprintf("%s.corrupt-%s-%d", s.Path, s.now().Format("20060102-150405"), os.Getpid())
	for n := 0; n < 1000; n++ {
		kept := stem
		if n > 0 {
			kept = fmt.Sprintf("%s-%d", stem, n)
		}
		f, err := os.OpenFile(kept, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			break
		}
		f.Close()
		if err := s.setAside(kept); err != nil {
			os.Remove(kept)
			break
		}
		s.warnf("The notifications file could not be read; it was kept as %s and a new one started", kept)
		return
	}
	s.warnf("The notifications file %s could not be read or set aside; it is left as it is and not written over", s.Path)
	s.stuck = true
}

func (s *Store) setAside(kept string) error {
	err := renameFile(s.Path, kept)
	if !errors.Is(err, syscall.EBUSY) && !errors.Is(err, syscall.EXDEV) {
		return err
	}
	blob, err := fileio.ReadRegular(s.Path, ownfile.MaxSize)
	if err != nil {
		return err
	}
	if err := os.WriteFile(kept, blob, 0o600); err != nil {
		return err
	}
	return os.WriteFile(s.Path, []byte("[]\n"), 0o600)
}

func (s *Store) Convert() error {
	unlock := s.lock()
	defer unlock()
	entries, next := s.readState()
	if !s.old {
		return nil
	}
	return s.writeWith(s.file().WriteJSON, entries, next)
}

var renameFile = os.Rename

var ErrUnreadable = errors.New("the notifications file cannot be read, so it is not written over")

func (s *Store) writeFile(entries []yamlrt.Map, next int64) error {
	return s.writeWith(s.file().Write, entries, next)
}

func (s *Store) writeWith(write func(any) error, entries []yamlrt.Map, next int64) error {
	if s.stuck {
		return ErrUnreadable
	}
	s.writeCounter(next)
	list := make([]any, len(entries))
	for i, e := range entries {
		list[i] = e
	}
	return write(list)
}

func (s *Store) recentlyLogged(entries []yamlrt.Map, msg string, now time.Time) bool {
	for i := len(entries) - 1; i >= 0; i-- {
		ts, isStr := get(entries[i], "ts").(string)
		if !isStr {
			continue
		}
		t, ok := parseTS(ts)
		if !ok {
			continue
		}
		age := float64(now.UnixNano())/1e9 - float64(t.Unix())
		if age > DedupeWindow {
			return false
		}
		if m, isStr := get(entries[i], "msg").(string); isStr && m == msg {
			return true
		}
	}
	return false
}

type Message struct {
	Text string
	Spec *i18n.Spec
}

func Plain(text string) Message { return Message{Text: text} }

func Translated(spec *i18n.Spec) Message {
	return Message{Text: i18n.Render(spec, i18n.Null), Spec: spec}
}

var errEmpty = errors.New("empty notification")

func (s *Store) Add(typ string, msg Message, category string, webhook bool) bool {
	text := settings.PyStrip(msg.Text)
	if text == "" {
		return false
	}
	now := s.now()
	entry := yamlrt.Map{
		{Key: "ts", Value: now.Format(tsLayout)},
		{Key: "type", Value: typ},
		{Key: "msg", Value: text},
		{Key: "category", Value: category},
		{Key: "at", Value: now.Unix()},
	}
	if msg.Spec != nil {
		entry = append(entry, yamlrt.Item{Key: "i18n", Value: SpecValue(msg.Spec)})
	}
	unlock := s.lock()
	entries, next := s.readState()
	if s.recentlyLogged(entries, text, now) {
		unlock()
		return false
	}
	entry = append(entry, yamlrt.Item{Key: "id", Value: next})
	entries = append(entries, entry)
	if len(entries) > MaxEntries {
		entries = entries[len(entries)-MaxEntries:]
	}
	err := s.writeFile(entries, next+1)
	unlock()
	if err != nil {
		s.warnf("Failed to store notification: %v", err)
		return false
	}
	if webhook {
		out := text
		if msg.Spec != nil {
			if r := settings.PyStrip(i18n.Render(msg.Spec, s.outgoing())); r != "" {
				out = r
			}
		}
		ts := now.Format(tsLayout)
		run := s.Async
		if run == nil {
			run = func(f func()) { go f() }
		}
		s.sending.Add(1)
		run(func() {
			defer s.sending.Add(-1)
			s.fire(typ, out, ts, category)
		})
	}
	return true
}

func (s *Store) WaitSent(ctx context.Context) bool {
	for s.sending.Load() > 0 {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
	return true
}

func SpecValue(sp *i18n.Spec) yamlrt.Map {
	m := yamlrt.Map{{Key: "id", Value: sp.ID}}
	if sp.Ctx != "" {
		m = append(m, yamlrt.Item{Key: "ctx", Value: sp.Ctx})
	}
	if sp.Plural != nil {
		m = append(m, yamlrt.Item{Key: "plural", Value: *sp.Plural}, yamlrt.Item{Key: "n", Value: sp.N})
	}
	if len(sp.Params) > 0 {
		p := yamlrt.Map{}
		for _, it := range sp.Params {
			v := it.Value
			if sub, ok := v.(*i18n.Spec); ok {
				v = SpecValue(sub)
			}
			p = append(p, yamlrt.Item{Key: it.Key, Value: v})
		}
		m = append(m, yamlrt.Item{Key: "params", Value: p})
	}
	return m
}

func (s *Store) List() []yamlrt.Map {
	unlock := s.lock()
	defer unlock()
	entries, _ := s.readState()
	if len(entries) > MaxEntries {
		entries = entries[len(entries)-MaxEntries:]
	}
	out := make([]yamlrt.Map, len(entries))
	for i := range entries {
		out[len(entries)-1-i] = entries[i]
	}
	return out
}

func (s *Store) DeleteByID(id int64) (bool, error) {
	unlock := s.lock()
	defer unlock()
	entries, next := s.readState()
	keep := entries[:0:0]
	for _, e := range entries {
		if v, ok := asInt(get(e, "id")); !ok || v != id {
			keep = append(keep, e)
		}
	}
	if len(keep) == len(entries) {
		return false, nil
	}
	return true, s.writeFile(keep, next)
}

func (s *Store) DeleteFirst(ts string) error {
	unlock := s.lock()
	defer unlock()
	entries, next := s.readState()
	for i, e := range entries {
		if v, isStr := get(e, "ts").(string); isStr && v == ts {
			entries = append(entries[:i:i], entries[i+1:]...)
			break
		}
	}
	return s.writeFile(entries, next)
}

func (s *Store) Clear() error {
	unlock := s.lock()
	defer unlock()
	_, next := s.readState()
	return s.writeFile(nil, next)
}

func (s *Store) HighestID() int64 {
	unlock := s.lock()
	defer unlock()
	entries, _ := s.readState()
	h := int64(0)
	for _, e := range entries {
		if v, _ := asInt(get(e, "id")); v > h {
			h = v
		}
	}
	return h
}
