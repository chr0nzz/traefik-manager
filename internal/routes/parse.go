package routes

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const MaxFileBytes = 16 << 20

const maxDepth = 100

type Parsed struct {
	Path      string
	Exists    bool
	Display   *Dict
	ReadError bool
	Error     *string
	Dropped   []string
	Lost      bool

	doc       *yamlrt.Doc
	root      *yaml.Node
	templated bool
	keyIndex  map[*yaml.Node]map[string]int
	entries   map[*yaml.Node]map[string]int
	restorer  *yamlrt.Restorer
	src       string
	lines     []string
}

var noContext = context.Background()

const dupError = "while constructing a mapping"

func ReadFile(path string) (*Parsed, error) {
	return ReadFileContext(context.Background(), nil, path)
}

func ReadFileContext(ctx context.Context, budget *Budget, path string) (*Parsed, error) {
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	out := &Parsed{Path: path, Display: NewDict()}
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrPermission) {
		out.Exists, out.ReadError = true, true
		return out, nil
	}
	if err != nil {
		return out, nil
	}
	out.Exists = true
	if st.IsDir() {
		out.ReadError = true
		return out, nil
	}
	if !st.Mode().IsRegular() {
		out.ReadError = true
		return out, nil
	}
	raw, err := fileio.ReadRegular(path, MaxFileBytes)
	if errors.Is(err, fileio.ErrTooLarge) {
		return out.failed(TooLarge), nil
	}
	if err != nil {
		out.ReadError = true
		return out, nil
	}
	if !utf8.Valid(raw) {
		out.ReadError = true
		return out, nil
	}
	return parseInto(ctx, orNew(budget), out, raw)
}

func ParseText(name string, raw string) (*Parsed, error) {
	return ParseTextContext(context.Background(), nil, name, raw)
}

func ParseTextContext(ctx context.Context, budget *Budget, name string, raw string) (*Parsed, error) {
	out := &Parsed{Path: name, Exists: true, Display: NewDict()}
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	if len(raw) > MaxFileBytes {
		return out.failed(TooLarge), nil
	}
	if !utf8.ValidString(raw) {
		out.ReadError = true
		return out, nil
	}
	return parseInto(ctx, orNew(budget), out, []byte(raw))
}

func ParseAgentText(ctx context.Context, budget *Budget, name, raw string) (*Parsed, error) {
	return ParseTextContext(ctx, budget, name, raw)
}

func printable(r rune) bool {
	return r == 0x09 || r == 0x0A || r == 0x0D || (r >= 0x20 && r <= 0x7E) || r == 0x85 ||
		(r >= 0xA0 && r <= 0xD7FF) || (r >= 0xE000 && r <= 0xFFFD) || (r >= 0x10000 && r <= 0x10FFFF)
}

func normalized(raw []byte) string {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func singleDocument(src string) (*yaml.Node, bool) {
	dec := yaml.NewDecoder(strings.NewReader(src))
	var first yaml.Node
	if err := dec.Decode(&first); err != nil {
		if errors.Is(err, io.EOF) {
			return &first, true
		}
		return nil, false
	}
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return &first, true
}

const (
	whyBudget    = "request memory budget"
	whyValues    = "too many values"
	whyTemplates = "restored templates too large"
)

func parseInto(ctx context.Context, budget *Budget, out *Parsed, raw []byte) (*Parsed, error) {
	if budget.full && len(raw) > smallFile {
		return out.failed(TooLarge), nil
	}
	before, exact, why := *budget, *out, ""
	p, err := parseExact(ctx, budget, &exact, raw, &why)
	if err == nil {
		return p, nil
	}
	*budget = before
	if ctx.Err() == nil && why != whyBudget && why != whyValues && why != whyTemplates {
		wide := *out
		if p, err = parseWide(ctx, budget, &wide, raw); err == nil {
			return p, nil
		}
		*budget = before
	}
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	budget.full = true
	return out.failed(TooLarge), nil
}

func parseExact(ctx context.Context, budget *Budget, out *Parsed, raw []byte, why *string) (p *Parsed, err error) {
	defer guard(&err, why)
	budget.spend(rawByteCost * len(raw))
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		return nil, ErrUndecided
	}
	src := normalized(raw)
	sanitized, mapping := yamlrt.SanitizeTemplates(src)
	for _, r := range sanitized {
		if !printable(r) {
			return nil, ErrUndecided
		}
	}
	docNode, prepaid, ok := countedDocument(budget, sanitized)
	if !ok || ctx.Err() != nil {
		return nil, ErrUndecided
	}
	if docNode.Kind == 0 || len(docNode.Content) == 0 {
		if settings.UnusualText(sanitized) != "" {
			return nil, ErrUndecided
		}
		return out, nil
	}
	if f := settings.UnusualYAML(sanitized, docNode); f != "" || ctx.Err() != nil {
		return nil, ErrUndecided
	}
	root := docNode.Content[0]
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	c := &converter{ctx: ctx, restorer: yamlrt.NewRestorer(mapping), budget: 2*len(sanitized) + 1<<20, req: budget, prepaid: prepaid, tmplKeys: len(mapping) > 0}
	data := c.value(root, 0)
	if ctx.Err() != nil {
		return nil, ErrUndecided
	}
	if c.dup {
		e := dupError
		out.Error = &e
	} else {
		d, err := yamlrt.Parse(raw)
		if err != nil {
			return nil, ErrUndecided
		}
		out.doc = d
	}
	out.root = root
	out.templated = len(mapping) > 0
	out.restorer = c.restorer
	if strings.Count(src, "\n") == strings.Count(sanitized, "\n") {
		out.src = src
	}
	if data == nil {
		return out, nil
	}
	m, isMap := data.(*Dict)
	if !isMap {
		out.Dropped = []string{""}
		return out, nil
	}
	out.show(m)
	return out, nil
}

func (p *Parsed) show(m *Dict) {
	normalizeEmpty(m)
	p.Dropped, p.Lost = dropMalformed(m)
	p.Display = m
}

var protoSections = []struct {
	proto    string
	sections []string
}{
	{"http", []string{"routers", "services", "middlewares", "serversTransports"}},
	{"tcp", []string{"routers", "services", "middlewares", "serversTransports"}},
	{"udp", []string{"routers", "services"}},
	{"tls", []string{"options", "stores"}},
}

func normalizeEmpty(data *Dict) {
	for _, ps := range protoSections {
		v, ok := data.Get(ps.proto)
		if !ok {
			continue
		}
		if v == nil {
			data.Set(ps.proto, NewDict())
			continue
		}
		block, ok := v.(*Dict)
		if !ok {
			continue
		}
		for _, s := range ps.sections {
			if sv, ok := block.Get(s); ok && sv == nil {
				block.Set(s, NewDict())
			}
		}
	}
}

func (d *Dict) Delete(k string) {
	if _, ok := d.M[k]; !ok {
		return
	}
	delete(d.M, k)
	for i, key := range d.Keys {
		if key == k {
			d.Keys = append(d.Keys[:i:i], d.Keys[i+1:]...)
			return
		}
	}
}

func dropMalformed(data *Dict) (dropped []string, lost bool) {
	dropped = []string{}
	for _, ps := range protoSections {
		v, ok := data.Get(ps.proto)
		if !ok {
			continue
		}
		block, ok := v.(*Dict)
		if !ok {
			lost = lost || showTrue(v)
			data.Delete(ps.proto)
			dropped = append(dropped, ps.proto)
			continue
		}
		for _, s := range ps.sections {
			if sv, ok := block.Get(s); ok && !isDict(sv) {
				lost = lost || showTrue(sv)
				block.Delete(s)
				dropped = append(dropped, ps.proto+"."+s)
			}
		}
	}
	return dropped, lost
}

type converter struct {
	ctx      context.Context
	restorer *yamlrt.Restorer
	budget   int
	req      *Budget
	prepaid  int
	out      int
	dup      bool
	tmplKeys bool
	show     func(string) string
}

const maxRestoreTotal = 2 * MaxFileBytes

func (c *converter) restore(s string) string {
	if c.show != nil {
		return c.show(s)
	}
	if c.restorer.Keys() == 0 || !strings.Contains(s, "__TM_TEMPLATE_") {
		return s
	}
	if c.out+len(s) > maxRestoreTotal {
		stop(whyTemplates)
	}
	out, ok := c.restorer.RestoreContext(c.ctx, s, maxRestoreTotal-c.out)
	if !ok {
		stop(whyTemplates)
	}
	c.out += len(out)
	c.req.spend(len(out))
	return out
}

func quoted(n *yaml.Node) bool {
	return n.Style&(yaml.SingleQuotedStyle|yaml.DoubleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0
}

func keyText(n *yaml.Node) string {
	if n.Kind != yaml.ScalarNode {
		stop("key is not a scalar")
	}
	if quoted(n) {
		return n.Value
	}
	if yamlrt.ResolvePlain(n.Value) != "!!str" {
		stop("key is not a string")
	}
	return n.Value
}

func (c *converter) value(n *yaml.Node, depth int) any {
	if depth > maxDepth {
		stop("too deep")
	}
	c.budget--
	if c.budget < 0 {
		stop(whyValues)
	}
	if c.prepaid > 0 {
		c.prepaid--
	} else {
		c.req.spend(valueCost)
	}
	if c.budget&0xfff == 0 && c.ctx.Err() != nil {
		stop("cancelled")
	}
	switch n.Kind {
	case yaml.AliasNode:
		if n.Alias == nil {
			stop("alias")
		}
		return c.value(n.Alias, depth+1)
	case yaml.MappingNode:
		d := NewDict()
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := keyText(n.Content[i])
			if c.tmplKeys && strings.Contains(k, "__TM_TEMPLATE_") {
				stop("template in a key: v1 shows its marker nonce")
			}
			if c.show != nil {
				if yamlrt.HasTemplate(k) {
					stop("template key written with escapes")
				}
				k = c.show(k)
			}
			if d.Has(k) {
				c.dup = true
				continue
			}
			d.Set(k, c.value(n.Content[i+1], depth+1))
		}
		return d
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, item := range n.Content {
			out = append(out, c.value(item, depth+1))
		}
		return out
	case yaml.ScalarNode:
		if quoted(n) {
			return c.restore(n.Value)
		}
		return c.plain(n.Value)
	}
	stop("node kind")
	return nil
}

var (
	intForm   = regexp.MustCompile(`^[-+]?[0-9_]+$`)
	floatForm = regexp.MustCompile(`^[-+]?(?:[0-9][0-9_]*\.[0-9_]*(?:[eE][-+]?[0-9]+)?|[0-9][0-9_]*[eE][-+]?[0-9]+|\.[0-9_]+(?:[eE][-+][0-9]+)?)$`)
)

func (c *converter) plain(v string) any {
	switch yamlrt.ResolvePlain(v) {
	case "!!str":
		return c.restore(v)
	case "!!null":
		return nil
	case "!!bool":
		return strings.EqualFold(v, "true")
	case "!!int":
		return plainInt(v)
	case "!!float":
		if !floatForm.MatchString(v) {
			stop("special float")
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(v, "_", ""), 64)
		if err != nil {
			stop("float out of range")
		}
		return f
	}
	stop("plain scalar kind")
	return nil
}

func plainInt(v string) int64 {
	s := strings.ReplaceAll(v, "_", "")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "0b"):
		base, s = 2, s[2:]
	case strings.HasPrefix(s, "0x"):
		base, s = 16, s[2:]
	case strings.HasPrefix(s, "0o"):
		base, s = 8, s[2:]
	default:
		if !intForm.MatchString(v) {
			stop("int form")
		}
	}
	if s == "" {
		stop("empty int")
	}
	n, err := strconv.ParseUint(s, base, 63)
	if err != nil {
		stop("int out of range")
	}
	if neg {
		return -int64(n)
	}
	return int64(n)
}
