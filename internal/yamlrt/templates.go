package yamlrt

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

const MaxRestoreBytes = 32 << 20

var ErrRestoreTooLarge = errors.New("yamlrt: restored templates are too large")

var (
	goTemplate = regexp.MustCompile(`\{\{[^}]*\}\}`)
	hidden     = regexp.MustCompile(`\{\{[^}]*\}\}|__TM_TEMPLATE_`)
)

const templatePrefix = "__TM_TEMPLATE_"

func SanitizeTemplates(raw string) (string, map[string]string) { return sanitizeTemplates(raw) }

func sanitizeTemplates(raw string) (string, map[string]string) {
	mapping := map[string]string{}
	if !goTemplate.MatchString(raw) {
		return raw, mapping
	}
	n := 0
	out := hidden.ReplaceAllStringFunc(raw, func(m string) string {
		key := templatePrefix + strconv.Itoa(n) + "__"
		mapping[key] = m
		n++
		return key
	})
	return out, mapping
}

type Restorer struct{ values []string }

func NewRestorer(mapping map[string]string) *Restorer {
	r := &Restorer{values: make([]string, len(mapping))}
	for k, v := range mapping {
		if i := templateIndex(k); i < len(r.values) {
			r.values[i] = v
		}
	}
	return r
}

func (r *Restorer) Keys() int { return len(r.values) }

func (r *Restorer) RestoreLimited(s string, maxLen int) (string, bool) {
	return r.RestoreContext(context.Background(), s, maxLen)
}

func (r *Restorer) RestoreContext(ctx context.Context, s string, maxLen int) (string, bool) {
	if maxLen < 0 || len(s) > maxLen {
		return "", false
	}
	if len(r.values) == 0 || !strings.Contains(s, templatePrefix) {
		return s, true
	}
	return r.scan(ctx, s, maxLen)
}

type placeholder struct {
	start, end, idx int
}

func (r *Restorer) scan(ctx context.Context, s string, maxLen int) (string, bool) {
	var found []placeholder
	for from := 0; ; {
		if len(found)&0xfff == 0xfff && ctx.Err() != nil {
			return "", false
		}
		i := strings.Index(s[from:], templatePrefix)
		if i < 0 {
			break
		}
		start := from + i
		from = start + 1
		j := start + len(templatePrefix)
		k := j
		for k < len(s) && s[k] >= '0' && s[k] <= '9' {
			k++
		}
		if k == j || k-j > 9 || (s[j] == '0' && k-j > 1) || !strings.HasPrefix(s[k:], "__") {
			continue
		}
		n, _ := strconv.Atoi(s[j:k])
		if n >= len(r.values) {
			continue
		}
		found = append(found, placeholder{start: start, end: k + 2, idx: n})
		from = k + 2
	}
	if len(found) == 0 {
		return s, true
	}
	size := len(s)
	for _, p := range found {
		size += len(r.values[p.idx]) - (p.end - p.start)
		if size > maxLen {
			return "", false
		}
	}
	var b strings.Builder
	b.Grow(size)
	last := 0
	for _, p := range found {
		b.WriteString(s[last:p.start])
		b.WriteString(r.values[p.idx])
		last = p.end
	}
	b.WriteString(s[last:])
	return b.String(), true
}

func restoreTemplates(s string, mapping map[string]string) (string, error) {
	if len(mapping) == 0 {
		return s, nil
	}
	out, ok := NewRestorer(mapping).RestoreLimited(s, MaxRestoreBytes)
	if !ok {
		return "", ErrRestoreTooLarge
	}
	return out, nil
}

func templateIndex(key string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(key, templatePrefix), "__"))
	return n
}
