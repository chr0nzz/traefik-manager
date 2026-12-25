package yamlrt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

type Item struct {
	Key   string
	Value any
}

type Map []Item

func (m Map) Get(key string) (any, bool) {
	for _, it := range m {
		if it.Key == key {
			return it.Value, true
		}
	}
	return nil, false
}

func FromValue(v any) (*yaml.Node, error) {
	switch t := v.(type) {
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagNull}, nil
	case *yaml.Node:
		return t, nil
	case string:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: t}, nil
	case bool:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagBool, Value: strconv.FormatBool(t)}, nil
	case int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagInt, Value: strconv.Itoa(t)}, nil
	case int64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagInt, Value: strconv.FormatInt(t, 10)}, nil
	case float64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagFloat, Value: pythonFloat(t)}, nil
	case json.Number:
		s := t.String()
		if strings.ContainsAny(s, ".eE") {
			f, err := t.Float64()
			if err != nil {
				return nil, err
			}
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagFloat, Value: pythonFloat(f)}, nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagInt, Value: s}, nil
	case Map:
		n := &yaml.Node{Kind: yaml.MappingNode, Tag: tagMap}
		for _, it := range t {
			k := &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: it.Key}
			c, err := FromValue(it.Value)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, k, c)
		}
		return n, nil
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode, Tag: tagSeq}
		for _, x := range t {
			c, err := FromValue(x)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, c)
		}
		return n, nil
	case []string:
		items := make([]any, len(t))
		for i, s := range t {
			items[i] = s
		}
		return FromValue(items)
	}
	return nil, fmt.Errorf("yamlrt: cannot represent %T", v)
}

func pythonFloat(f float64) string {
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	exp := 0
	if f != 0 {
		exp = int(math.Floor(math.Log10(math.Abs(f))))
	}
	var s string
	if exp < -4 || exp >= 16 {
		s = strconv.FormatFloat(f, 'e', -1, 64)
		mant, e, _ := strings.Cut(s, "e")
		n, _ := strconv.Atoi(e)
		sign := "+"
		if n < 0 {
			sign, n = "-", -n
		}
		s = mant + "e" + sign + fmt.Sprintf("%02d", n)
	} else {
		s = strconv.FormatFloat(f, 'f', -1, 64)
		if !strings.Contains(s, ".") {
			s += ".0"
		}
	}
	return s
}

func Marshal(v any) ([]byte, error) {
	n, err := FromValue(v)
	if err != nil {
		return nil, err
	}
	return Encode(n), nil
}

func Encode(n *yaml.Node) []byte {
	e := &emitter{}
	if n.Kind == yaml.MappingNode && len(n.Content) == 0 || n.Kind == yaml.SequenceNode && len(n.Content) == 0 {
		e.write(e.inline(n, 0, false, true))
		e.newline()
		return []byte(e.buf.String())
	}
	e.emitRoot(n)
	return []byte(e.buf.String())
}

func (d *Doc) Bytes() ([]byte, error) {
	return d.BytesWith(d.Templates)
}

func (d *Doc) BytesWith(templates map[string]string) ([]byte, error) {
	e := &emitter{d: d, aliased: map[string]bool{}, compact: d.compact}
	collectAliases(d.Root, e.aliased)
	for _, g := range d.head {
		e.write(g + "\n")
	}
	if d.empty || d.Root == nil {
		e.write("{}\n")
	} else {
		e.emitRoot(d.Root)
	}
	out, err := restoreTemplates(e.buf.String(), templates)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

func DecodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	v, err := decodeJSONValue(dec)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func decodeJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := Map{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				m = append(m, Item{Key: kt.(string), Value: v})
			}
			_, err := dec.Token()
			return m, err
		case '[':
			l := []any{}
			for dec.More() {
				v, err := decodeJSONValue(dec)
				if err != nil {
					return nil, err
				}
				l = append(l, v)
			}
			_, err := dec.Token()
			return l, err
		}
	}
	return tok, nil
}

func collectAliases(n *yaml.Node, out map[string]bool) {
	var seen map[*yaml.Node]bool
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		target := n
		if n.Kind == yaml.AliasNode {
			target = n.Alias
		}
		if target != nil && target.Anchor != "" {
			if seen[target] {
				out[target.Anchor] = true
			}
			if seen == nil {
				seen = map[*yaml.Node]bool{}
			}
			seen[target] = true
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
}
