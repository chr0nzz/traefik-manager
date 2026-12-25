package decided

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
)

type Entry struct {
	List string         `json:"list"`
	At   int            `json:"at"`
	Is   map[string]any `json:"is"`
	Why  string         `json:"why"`
	V2   map[string]any `json:"v2"`
}

func Read(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(path, ".gz") {
		return raw, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

func decode(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	return dec.Decode(into)
}

func Beside(path string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(path, ".gz"), ".json") + "-v2.json"
	if _, err := os.Stat(base); err == nil {
		return base
	}
	return base + ".gz"
}

func Load(path string) ([]byte, []Entry, error) {
	raw, err := Read(path)
	if err != nil {
		return nil, nil, err
	}
	own, err := Read(Beside(path))
	if os.IsNotExist(err) {
		return raw, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var entries []Entry
	if err := decode(own, &entries); err != nil {
		return nil, nil, err
	}
	out, err := Apply(raw, entries)
	return out, entries, err
}

func Apply(raw []byte, entries []Entry) ([]byte, error) {
	var doc any
	if err := decode(raw, &doc); err != nil {
		return nil, err
	}
	for _, e := range entries {
		id := fmt.Sprintf("%s %d %v", e.List, e.At, e.Is)
		if e.Why == "" || len(e.V2) == 0 || len(e.Is) == 0 {
			return nil, fmt.Errorf("%s: a decided difference needs a reason, the case and an answer", id)
		}
		list, ok := doc.([]any)
		if m, isMap := doc.(map[string]any); isMap {
			list, ok = m[e.List].([]any)
		}
		if !ok || e.At < 0 || e.At >= len(list) {
			return nil, fmt.Errorf("%s: there is no such case", id)
		}
		for name, want := range e.Is {
			if now, _ := field(list[e.At], name); !reflect.DeepEqual(now, want) {
				return nil, fmt.Errorf("%s: another case is there: %s is %v", id, name, now)
			}
		}
		for name, v2 := range e.V2 {
			now, there := field(list[e.At], name)
			if !there && v2 != nil || there && reflect.DeepEqual(now, v2) {
				return nil, fmt.Errorf("%s: v1 has the same %s, so it is no difference", id, name)
			}
			set(list[e.At], name, v2)
		}
	}
	return json.Marshal(doc)
}

func field(item any, name string) (any, bool) {
	switch x := item.(type) {
	case map[string]any:
		v, ok := x[name]
		return v, ok
	case []any:
		if i, err := strconv.Atoi(name); err == nil && i >= 0 && i < len(x) {
			return x[i], true
		}
	}
	return nil, false
}

func set(item any, name string, v any) {
	switch x := item.(type) {
	case map[string]any:
		x[name] = v
	case []any:
		i, _ := strconv.Atoi(name)
		x[i] = v
	}
}
