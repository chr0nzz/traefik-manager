package monitor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	HostServer = "host"
	keySep     = "|"
	notANumber = "\x00tm-not-a-number\x00"
)

var errState = errors.New("not a monitor state")

type State struct {
	m         yamlrt.Map
	before    float64
	ranBefore bool
}

type Section struct {
	state *State
	name  string
}

func ServerKey(server, subject string) string { return server + keySep + subject }

func keyServer(key string) string {
	if server, _, found := strings.Cut(key, keySep); found {
		return server
	}
	return HostServer
}

func put(m yamlrt.Map, k string, v any) yamlrt.Map {
	for i := range m {
		if m[i].Key == k {
			m[i].Value = v
			return m
		}
	}
	return append(m, yamlrt.Item{Key: k, Value: v})
}

func drop(m yamlrt.Map, gone func(key string) bool) yamlrt.Map {
	out := yamlrt.Map{}
	for _, it := range m {
		if !gone(it.Key) {
			out = append(out, it)
		}
	}
	return out
}

func (s *State) Section(name string) *Section {
	if v, _ := s.m.Get(name); v != nil {
		if _, ok := v.(yamlrt.Map); ok {
			return &Section{s, name}
		}
	}
	s.m = put(s.m, name, yamlrt.Map{})
	return &Section{s, name}
}

func (s *State) LastRun() (float64, bool) { return s.before, s.ranBefore }

func (s *State) copy() *State {
	m, _ := clone(s.m).(yamlrt.Map)
	return &State{m: m}
}

func (s *State) Draft(name string) *Section {
	m, _ := clone(s.Section(name).items()).(yamlrt.Map)
	return &Section{&State{m: yamlrt.Map{{Key: name, Value: m}}}, name}
}

func (s *State) Commit(draft *Section) { s.Section(draft.name).Replace(draft.items()) }

func (c *Section) items() yamlrt.Map {
	v, _ := c.state.m.Get(c.name)
	m, _ := v.(yamlrt.Map)
	return m
}

func (c *Section) store(m yamlrt.Map) { c.state.m = put(c.state.m, c.name, m) }

func (c *Section) Get(key string) (any, bool) { return c.items().Get(key) }

func (c *Section) Set(key string, v any) { c.store(put(c.items(), key, v)) }

func (c *Section) Delete(key string) {
	c.store(drop(c.items(), func(k string) bool { return k == key }))
}

func (c *Section) Replace(m yamlrt.Map) { c.store(m) }

func (c *Section) Keys() []string {
	var out []string
	for _, it := range c.items() {
		out = append(out, it.Key)
	}
	return out
}

func (c *Section) Prune(known map[string]bool) {
	c.store(drop(c.items(), func(k string) bool { return !known[keyServer(k)] }))
}

func (c *Section) MigrateHostKeys() {
	old := c.items()
	out := drop(old, func(k string) bool { return !strings.Contains(k, keySep) })
	taken := make(map[string]bool, len(out))
	for _, it := range out {
		taken[it.Key] = true
	}
	for _, it := range old {
		if strings.Contains(it.Key, keySep) {
			continue
		}
		key := ServerKey(HostServer, it.Key)
		if !taken[key] {
			out = append(out, yamlrt.Item{Key: key, Value: it.Value})
		}
	}
	c.store(out)
}

func clone(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := make(yamlrt.Map, len(x))
		for i, it := range x {
			out[i] = yamlrt.Item{Key: it.Key, Value: clone(it.Value)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = clone(e)
		}
		return out
	}
	return v
}

func quoteNumbers(raw []byte) []byte {
	if !bytes.Contains(raw, []byte("NaN")) && !bytes.Contains(raw, []byte("Infinity")) {
		return raw
	}
	mark, _ := json.Marshal(notANumber)
	var out bytes.Buffer
	inString, escaped := false, false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if !inString {
			skip := 0
			for _, word := range []string{"-Infinity", "Infinity", "NaN"} {
				if bytes.HasPrefix(raw[i:], []byte(word)) {
					skip = len(word)
					break
				}
			}
			if skip > 0 {
				out.Write(mark)
				i += skip - 1
				continue
			}
		}
		switch {
		case escaped:
			escaped = false
		case inString && ch == '\\':
			escaped = true
		case ch == '"':
			inString = !inString
		}
		out.WriteByte(ch)
	}
	return out.Bytes()
}

func withoutMarks(v any) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := yamlrt.Map{}
		for _, it := range x {
			if it.Value != any(notANumber) {
				out = append(out, yamlrt.Item{Key: it.Key, Value: withoutMarks(it.Value)})
			}
		}
		return out
	case []any:
		for i, e := range x {
			if x[i] = withoutMarks(e); e == any(notANumber) {
				x[i] = nil
			}
		}
	}
	return v
}

func decodeJSON(raw []byte) (any, error) {
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(quoteNumbers(raw)))
	dec.UseNumber()
	v, err := flaskjson.DecodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errState
	}
	if v == any(notANumber) {
		return nil, nil
	}
	return withoutMarks(v), nil
}

func parseState(raw []byte) (yamlrt.Map, error) {
	if len(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))) == 0 {
		return yamlrt.Map{}, nil
	}
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(yamlrt.Map)
	if !ok {
		return nil, errState
	}
	return m, nil
}

type File struct {
	Path string
	Info *log.Logger
	Warn *log.Logger
	Now  func() time.Time

	memory  yamlrt.Map
	unsaved bool
	blocked bool
	told    map[string]bool
}

func (f *File) warnOnce(what, format string, args ...any) {
	if f.told[what] || f.Warn == nil {
		return
	}
	if f.told == nil {
		f.told = map[string]bool{}
	}
	f.told[what] = true
	f.Warn.Printf(format, args...)
}

func (f *File) remembered() *State {
	m, _ := clone(f.memory).(yamlrt.Map)
	return &State{m: m}
}

func (f *File) Read() *State {
	f.blocked = false
	raw, err := fileio.ReadRegular(f.Path, fileio.MaxStateRead)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f.remembered()
	case errors.Is(err, fileio.ErrTooLarge):
	case err != nil:
		f.blocked = true
		f.warnOnce("read", "The monitor state %s cannot be read; it is left as it is and not written over: %v", f.Path, err)
		return f.remembered()
	default:
		m, perr := parseState(raw)
		if perr == nil {
			delete(f.told, "read")
			if f.unsaved {
				return f.remembered()
			}
			return &State{m: m}
		}
	}
	kept, err := f.setAside(raw)
	if err != nil {
		f.blocked = true
		f.warnOnce("read", "The monitor state %s is broken and could not be set aside; it is not written over: %v", f.Path, err)
		return f.remembered()
	}
	if f.Warn != nil {
		f.Warn.Printf("The monitor state could not be read; it was kept as %s and a new one started", kept)
	}
	return f.remembered()
}

func (f *File) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

func (f *File) setAside(raw []byte) (string, error) {
	stem := fmt.Sprintf("%s.corrupt-%s-%d", f.Path, f.now().Format("20060102-150405"), os.Getpid())
	for n := 0; n < 1000; n++ {
		kept := stem
		if n > 0 {
			kept = fmt.Sprintf("%s-%d", stem, n)
		}
		out, err := os.OpenFile(kept, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		err = renameState(f.Path, kept)
		if errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EXDEV) {
			if err = nil; raw == nil {
				err = fileio.ErrTooLarge
			} else {
				_, err = out.Write(raw)
			}
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(kept)
			return "", err
		}
		return kept, nil
	}
	return "", fs.ErrExist
}

var renameState = os.Rename

func (f *File) Write(s *State) {
	f.memory, _ = clone(s.m).(yamlrt.Map)
	if f.blocked {
		f.unsaved = true
		return
	}
	err := fileio.WriteAtomic(f.Path, []byte(notify.PyJSONDump(s.m)), fileio.Options{UmaskNew: true, Logger: f.Info})
	f.unsaved = err != nil
	if err != nil {
		f.warnOnce("write", "Failed to save the monitor state, it is kept in memory: %v", err)
		return
	}
	delete(f.told, "write")
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}
