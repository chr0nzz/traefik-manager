package dashboard

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const HostScope = "host"

var (
	ErrNotAMap = errors.New("a section is not a map or a list")
	errNotMap  = errors.New("the dashboard file is not a map")

	renameFile = os.Rename
)

type RefusedError struct {
	Path string
	Err  error
}

func (e *RefusedError) Error() string { return fmt.Sprintf("%s was not saved: %v", e.Path, e.Err) }
func (e *RefusedError) Unwrap() error { return e.Err }

func (e *RefusedError) Reason() string {
	var no syscall.Errno
	if errors.As(e.Err, &no) {
		text := no.Error()
		return strings.ToUpper(text[:1]) + text[1:]
	}
	return e.Err.Error()
}

type Scope struct {
	Groups    []any
	Overrides yamlrt.Map
	Order     []any
}

const (
	maxOrder     = 500
	maxGroupName = 200
)

func groupOrder(data yamlrt.Map) []any {
	v, sent := data.Get("group_order")
	list, isList := v.([]any)
	if !sent || !isList {
		return nil
	}
	out, seen := []any{}, map[string]bool{}
	for _, item := range list {
		name, isText := item.(string)
		if name = settings.PyStrip(name); !isText || name == "" || len(name) > maxGroupName || seen[name] || len(out) == maxOrder {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

type State struct{ doc yamlrt.Map }

type Config struct {
	Path  string
	Now   func() time.Time
	Info  *log.Logger
	Error *log.Logger
}

func (c Config) file() ownfile.File {
	return ownfile.File{Path: c.Path, Locked: true, Info: c.Info}
}

func (c Config) load() (yamlrt.Map, error) {
	doc, err := c.file().Read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !settings.Truthy(doc.Value) {
		return nil, nil
	}
	m, ok := doc.Value.(yamlrt.Map)
	if !ok {
		return nil, &ownfile.UnreadableError{Path: c.Path, Err: errNotMap}
	}
	return m, nil
}

func (c Config) Read() State {
	doc, err := c.load()
	if err != nil {
		c.errorf("Failed to read dashboard config")
	}
	return State{doc}
}

func (c Config) errorf(format string, args ...any) {
	if c.Error != nil {
		c.Error.Printf(format, args...)
	}
}

func ScopeKey(server string) string {
	if server = settings.PyStrip(server); server == HostScope {
		return ""
	}
	return server
}

func section(m yamlrt.Map, key string) (yamlrt.Map, error) {
	v, _ := m.Get(key)
	if !settings.Truthy(v) {
		return nil, nil
	}
	out, ok := v.(yamlrt.Map)
	if !ok {
		return nil, ErrNotAMap
	}
	return out, nil
}

func (s State) Scope(server string) (Scope, error) {
	data := s.doc
	if key := ScopeKey(server); key != "" {
		servers, err := section(data, "servers")
		if err != nil {
			return Scope{}, err
		}
		if data, err = section(servers, key); err != nil {
			return Scope{}, err
		}
	}
	return Clean(data)
}

func Clean(data yamlrt.Map) (Scope, error) {
	groups, _ := data.Get("custom_groups")
	list, ok := pyList(groups)
	if !ok {
		return Scope{}, ErrNotAMap
	}
	overrides, err := section(data, "route_overrides")
	if err != nil {
		return Scope{}, err
	}
	out := yamlrt.Map{}
	for _, it := range overrides {
		if ov, isMap := it.Value.(yamlrt.Map); isMap {
			out = append(out, yamlrt.Item{Key: it.Key, Value: cleanLink(ov)})
		}
	}
	return Scope{Groups: list, Overrides: out, Order: groupOrder(data)}, nil
}

func pyList(v any) ([]any, bool) {
	if !settings.Truthy(v) {
		return []any{}, true
	}
	out := []any{}
	switch x := v.(type) {
	case []any:
		return x, true
	case string:
		for _, r := range x {
			out = append(out, string(r))
		}
		return out, true
	case yamlrt.Map:
		for _, it := range x {
			out = append(out, it.Key)
		}
		return out, true
	}
	return nil, false
}

func cleanLink(ov yamlrt.Map) yamlrt.Map {
	out := make(yamlrt.Map, 0, len(ov))
	for _, it := range ov {
		if it.Key == "url" {
			link, _ := it.Value.(string)
			link = settings.PyStrip(link)
			if low := strings.ToLower(link); !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				continue
			}
			it.Value = link
		}
		out = append(out, it)
	}
	return out
}

func set(m yamlrt.Map, key string, v any) yamlrt.Map {
	out := append(yamlrt.Map{}, m...)
	for i := range out {
		if out[i].Key == key {
			out[i].Value = v
			return out
		}
	}
	return append(out, yamlrt.Item{Key: key, Value: v})
}

func (c Config) Save(server string, scope Scope) error {
	entry := yamlrt.Map{{Key: "custom_groups", Value: scope.Groups}, {Key: "route_overrides", Value: scope.Overrides}}
	if _, err := ownfile.Marshal(entry); err != nil {
		return ErrNotAMap
	}
	unlock := fileio.Lock(c.Path)
	defer unlock()
	doc, err := c.loadForWrite()
	if err != nil {
		return err
	}
	if key := ScopeKey(server); key != "" {
		servers, err := section(doc, "servers")
		if err != nil {
			return err
		}
		old, _ := servers.Get(key)
		was, _ := old.(yamlrt.Map)
		doc = set(doc, "servers", set(servers, key, withOrder(entry, was, scope.Order)))
	} else {
		doc = withOrder(set(set(doc, "custom_groups", scope.Groups), "route_overrides", scope.Overrides), doc, scope.Order)
	}
	if err := c.file().Write(doc); err != nil {
		return &RefusedError{Path: c.Path, Err: err}
	}
	return nil
}

func withOrder(entry, was yamlrt.Map, order []any) yamlrt.Map {
	if order == nil {
		order = groupOrder(was)
	}
	if len(order) == 0 {
		return deleted(entry, "group_order")
	}
	return set(entry, "group_order", order)
}

func deleted(m yamlrt.Map, key string) yamlrt.Map {
	out := make(yamlrt.Map, 0, len(m))
	for _, it := range m {
		if it.Key != key {
			out = append(out, it)
		}
	}
	return out
}

func (c Config) loadForWrite() (yamlrt.Map, error) {
	doc, err := c.load()
	var unreadable *ownfile.UnreadableError
	if errors.As(err, &unreadable) {
		doc, err = nil, c.setAside()
	}
	if err != nil {
		return nil, &RefusedError{Path: c.Path, Err: err}
	}
	return doc, nil
}

func (c Config) reserve() (string, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	stem := fmt.Sprintf("%s.corrupt-%s-%d", c.Path, now().Format("20060102-150405"), os.Getpid())
	for n := 0; n < 1000; n++ {
		name := stem
		if n > 0 {
			name = fmt.Sprintf("%s-%d", stem, n)
		}
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return name, f.Close()
	}
	return "", syscall.EEXIST
}

func (c Config) setAside() error {
	kept, err := c.reserve()
	if err != nil {
		return err
	}
	err = renameFile(c.Path, kept)
	if errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EXDEV) {
		err = c.copyAside(kept)
	}
	if err != nil {
		os.Remove(kept)
		return err
	}
	c.errorf("The dashboard file could not be read; it was kept as %s and a new one started", kept)
	return nil
}

func (c Config) copyAside(kept string) error {
	blob, err := fileio.ReadRegular(c.Path, ownfile.MaxSize)
	if err != nil {
		return err
	}
	if err := os.WriteFile(kept, blob, 0o600); err != nil {
		return err
	}
	return os.WriteFile(c.Path, []byte("{}\n"), 0o600)
}

func (c Config) Convert() error {
	unlock := fileio.Lock(c.Path)
	defer unlock()
	if doc, err := c.load(); err != nil || doc == nil {
		return err
	}
	_, err := c.file().Convert()
	return err
}
