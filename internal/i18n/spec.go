package i18n

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type Param struct {
	Key   string
	Value any
}

type Spec struct {
	ID     string
	Ctx    string
	Plural *string
	N      any
	Params []Param
}

var errFormat = errors.New("format error")

const maxFormatWidth = 1000

func Render(s *Spec, t *Translations) string {
	if t == nil {
		t = Null
	}
	params := make([]Param, 0, len(s.Params)+1)
	for _, p := range s.Params {
		if sub, ok := p.Value.(*Spec); ok {
			params = append(params, Param{p.Key, Render(sub, t)})
		} else {
			params = append(params, p)
		}
	}
	n := s.N
	if !truthyValue(n) {
		n = int64(0)
	}
	text, err := func() (string, error) {
		var text string
		if s.Plural != nil {
			if !hasParam(params, "num") {
				params = append(params, Param{"num", n})
			}
			count, ok := intArg(n)
			if !ok {
				return "", errFormat
			}
			var err error
			if s.Ctx != "" {
				text, err = t.NPGettext(s.Ctx, s.ID, *s.Plural, count)
			} else {
				text, err = t.NGettext(s.ID, *s.Plural, count)
			}
			if err != nil {
				return "", errFormat
			}
		} else if s.Ctx != "" {
			text = t.PGettext(s.Ctx, s.ID)
		} else {
			text = t.Gettext(s.ID)
		}
		if len(params) == 0 {
			return text, nil
		}
		return PercentFormat(text, params)
	}()
	if err == nil {
		return text
	}
	english := s.ID
	if s.Plural != nil && !isOne(s.N) {
		english = *s.Plural
	}
	if len(params) == 0 {
		return english
	}
	if out, err := PercentFormat(english, params); err == nil {
		return out
	}
	return english
}

func hasParam(ps []Param, k string) bool {
	for _, p := range ps {
		if p.Key == k {
			return true
		}
	}
	return false
}

func truthyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return true
}

func intArg(v any) (int64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int64:
		return x, true
	case int:
		return int64(x), true
	}
	return 0, false
}

func strOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return floatRepr(x)
	}
	return fmt.Sprint(v)
}

func floatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	a := math.Abs(f)
	if a != 0 && (a < 1e-4 || a >= 1e16) {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		mant, exp, _ := strings.Cut(s, "e")
		if len(exp) == 2 {
			exp = exp[:1] + "0" + exp[1:]
		}
		return mant + "e" + exp
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	return s
}

func lookupParam(ps []Param, k string) (any, bool) {
	for i := len(ps) - 1; i >= 0; i-- {
		if ps[i].Key == k {
			return ps[i].Value, true
		}
	}
	return nil, false
}

func PercentFormat(text string, params []Param) (string, error) {
	var b strings.Builder
	i := 0
	for i < len(text) {
		c := text[i]
		if c != '%' {
			b.WriteByte(c)
			i++
			continue
		}
		i++
		if i >= len(text) {
			return "", errFormat
		}
		if text[i] == '%' {
			b.WriteByte('%')
			i++
			continue
		}
		if text[i] != '(' {
			return "", errFormat
		}
		depth, j := 1, i+1
		for j < len(text) && depth > 0 {
			switch text[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
			j++
		}
		if depth != 0 {
			return "", errFormat
		}
		key := text[i+1 : j-1]
		i = j
		flags := ""
		for i < len(text) && strings.IndexByte("#0- +", text[i]) >= 0 {
			flags += string(text[i])
			i++
		}
		width := -1
		if i < len(text) && text[i] == '*' {
			return "", errFormat
		}
		start := i
		for i < len(text) && text[i] >= '0' && text[i] <= '9' {
			i++
		}
		if i > start {
			w, err := strconv.Atoi(text[start:i])
			if err != nil || w > maxFormatWidth {
				return "", errFormat
			}
			width = w
		}
		prec := -1
		if i < len(text) && text[i] == '.' {
			i++
			if i < len(text) && text[i] == '*' {
				return "", errFormat
			}
			ps := i
			for i < len(text) && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			p, err := strconv.Atoi(text[ps:i])
			if i > ps && (err != nil || p > maxFormatWidth) {
				return "", errFormat
			}
			prec = p
		}
		for i < len(text) && strings.IndexByte("hlL", text[i]) >= 0 {
			i++
		}
		if i >= len(text) {
			return "", errFormat
		}
		conv := text[i]
		i++
		v, ok := lookupParam(params, key)
		if !ok {
			return "", errFormat
		}
		s, err := convert(conv, v, flags, prec)
		if err != nil {
			return "", err
		}
		if width > 0 && len([]rune(s)) < width {
			pad := width - len([]rune(s))
			switch {
			case strings.Contains(flags, "-"):
				s += strings.Repeat(" ", pad)
			case strings.Contains(flags, "0") && strings.IndexByte("diouxXeEfFgG", conv) >= 0:
				sign := ""
				if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") || strings.HasPrefix(s, " ") {
					sign, s = s[:1], s[1:]
				}
				s = sign + strings.Repeat("0", pad) + s
			default:
				s = strings.Repeat(" ", pad) + s
			}
		}
		b.WriteString(s)
	}
	return b.String(), nil
}

func signed(s string, neg bool, flags string) string {
	switch {
	case neg:
		return "-" + s
	case strings.Contains(flags, "+"):
		return "+" + s
	case strings.Contains(flags, " "):
		return " " + s
	}
	return s
}

func convert(conv byte, v any, flags string, prec int) (string, error) {
	switch conv {
	case 's':
		s := strOf(v)
		if prec >= 0 && len([]rune(s)) > prec {
			s = string([]rune(s)[:prec])
		}
		return s, nil
	case 'd', 'i', 'u':
		var n int64
		switch x := v.(type) {
		case bool, int64, int:
			n, _ = intArg(x)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return "", errFormat
			}
			n = int64(x)
		default:
			return "", errFormat
		}
		neg := n < 0
		if neg {
			n = -n
		}
		s := strconv.FormatInt(n, 10)
		if prec > len(s) {
			s = strings.Repeat("0", prec-len(s)) + s
		}
		return signed(s, neg, flags), nil
	case 'f', 'F', 'e', 'E', 'g', 'G':
		var f float64
		switch x := v.(type) {
		case bool, int64, int:
			n, _ := intArg(x)
			f = float64(n)
		case float64:
			f = x
		default:
			return "", errFormat
		}
		if prec < 0 {
			prec = 6
		}
		neg := math.Signbit(f) && !math.IsNaN(f)
		s := strconv.FormatFloat(math.Abs(f), conv|0x20, prec, 64)
		if conv == 'g' || conv == 'G' {
			s = pyGeneral(math.Abs(f), prec, strings.Contains(flags, "#"))
		}
		if conv >= 'A' && conv <= 'Z' {
			s = strings.ToUpper(s)
		}
		return signed(fixExp(s), neg, flags), nil
	}
	return "", errFormat
}

func fixExp(s string) string {
	i := strings.IndexAny(s, "eE")
	if i < 0 {
		return s
	}
	mant, exp := s[:i+1], s[i+1:]
	sign := ""
	if exp != "" && (exp[0] == '+' || exp[0] == '-') {
		sign, exp = exp[:1], exp[1:]
	}
	if len(exp) < 2 {
		exp = "0" + exp
	}
	return mant + sign + exp
}

func pyGeneral(f float64, prec int, alt bool) string {
	if prec == 0 {
		prec = 1
	}
	if f == 0 {
		return "0"
	}
	exp := int(math.Floor(math.Log10(f)))
	r := strconv.FormatFloat(f, 'e', prec-1, 64)
	if e, err := strconv.Atoi(r[strings.IndexByte(r, 'e')+1:]); err == nil {
		exp = e
	}
	var s string
	if exp < -4 || exp >= prec {
		s = r
		if !alt {
			mant, e, _ := strings.Cut(s, "e")
			if strings.Contains(mant, ".") {
				mant = strings.TrimRight(strings.TrimRight(mant, "0"), ".")
			}
			s = mant + "e" + e
		}
	} else {
		s = strconv.FormatFloat(f, 'f', prec-1-exp, 64)
		if !alt && strings.Contains(s, ".") {
			s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
		}
	}
	return s
}

func SpecFrom(v any, get func(m any, k string) (any, bool), keys func(m any) []string) (*Spec, bool) {
	idV, ok := get(v, "id")
	if !ok {
		return nil, false
	}
	id, isStr := idV.(string)
	if !isStr {
		return nil, false
	}
	s := &Spec{ID: id}
	if c, ok := get(v, "ctx"); ok && truthyValue(c) {
		s.Ctx = strOf(c)
	}
	if p, ok := get(v, "plural"); ok && p != nil {
		ps := strOf(p)
		s.Plural = &ps
	}
	s.N, _ = get(v, "n")
	if pv, ok := get(v, "params"); ok && truthyValue(pv) {
		for _, k := range keys(pv) {
			val, _ := get(pv, k)
			if sub, ok := SpecFrom(val, get, keys); ok {
				s.Params = append(s.Params, Param{k, sub})
			} else {
				s.Params = append(s.Params, Param{k, val})
			}
		}
	}
	return s, true
}

func isOne(v any) bool {
	if f, ok := v.(float64); ok {
		return f == 1
	}
	n, ok := intArg(v)
	return ok && n == 1
}
