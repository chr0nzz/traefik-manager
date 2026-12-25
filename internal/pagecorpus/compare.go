package pagecorpus

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

type piece struct {
	where string
	token html.Token
	code  string
}

func scriptKind(tag html.Token) string {
	for _, a := range tag.Attr {
		if a.Key != "type" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(a.Val)) {
		case "", "text/javascript", "application/javascript":
			return "script"
		case "module":
			return "module"
		case "application/json", "application/ld+json", "importmap":
			return "json"
		}
		return "text"
	}
	return "script"
}

func pieces(page string) ([]piece, error) {
	z := html.NewTokenizer(strings.NewReader(page))
	var out []piece
	line, near, code := 1, "", ""
	for {
		kind := z.Next()
		at := line
		line += strings.Count(string(z.Raw()), "\n")
		if kind == html.ErrorToken {
			if z.Err() != io.EOF {
				return nil, z.Err()
			}
			return out, nil
		}
		tok := z.Token()
		p := piece{token: tok, code: code}
		code = ""
		if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
			near = "<" + tok.Data
			for _, a := range tok.Attr {
				if a.Key == "id" {
					near += " id=" + strconv.Quote(a.Val)
				}
			}
			near += ">"
			if tok.Data == "script" && kind == html.StartTagToken {
				code = scriptKind(tok)
			}
		}
		p.where = fmt.Sprintf("line %d, %s", at, near)
		out = append(out, p)
	}
}

func short(s string) string {
	if r := []rune(s); len(r) > 160 {
		return strconv.Quote(string(r[:160])) + "..."
	}
	return strconv.Quote(s)
}

func describe(tok html.Token) string {
	if tok.Type == html.TextToken {
		return "text " + short(tok.Data)
	}
	return tok.Type.String() + " " + short(tok.Data)
}

func (s *Scripts) Compare(v1, other string, max int) []string {
	want, err := pieces(v1)
	if err != nil {
		return []string{"the page of v1 cannot be read: " + err.Error()}
	}
	got, err := pieces(other)
	if err != nil {
		return []string{"the page cannot be read: " + err.Error()}
	}
	var out []string
	add := func(where, format string, args ...any) {
		out = append(out, where+": "+fmt.Sprintf(format, args...))
	}
	for i := 0; i < len(want) || i < len(got); i++ {
		if len(out) >= max {
			return out[:max]
		}
		switch {
		case i >= len(got):
			add(want[i].where, "the page ends, v1 goes on with %s", describe(want[i].token))
			return out
		case i >= len(want):
			add(got[i].where, "%s after the end of the v1 page", describe(got[i].token))
			return out
		}
		w, g := want[i], got[i]
		if w.token.Type != g.token.Type || (w.token.Type != html.TextToken && w.token.Data != g.token.Data) {
			add(w.where, "%s, v1 has %s", describe(g.token), describe(w.token))
			return out
		}
		if w.token.Type == html.TextToken {
			for _, d := range s.sameCode(w.code, w.token.Data, g.token.Data) {
				add(w.where, "%s", d)
			}
			continue
		}
		for n := 0; n < len(w.token.Attr) || n < len(g.token.Attr); n++ {
			if n >= len(g.token.Attr) {
				add(w.where, "attribute %s is missing", w.token.Attr[n].Key)
				break
			}
			if n >= len(w.token.Attr) {
				add(w.where, "attribute %s=%s, v1 has none", g.token.Attr[n].Key, short(g.token.Attr[n].Val))
				break
			}
			a, b := w.token.Attr[n], g.token.Attr[n]
			if a.Key != b.Key || a.Namespace != b.Namespace {
				add(w.where, "attribute %s, v1 has %s", b.Key, a.Key)
				break
			}
			for _, d := range s.sameCode(attributeKind(a.Key, a.Val), a.Val, b.Val) {
				add(w.where, "attribute %s: %s", a.Key, d)
			}
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out
}

func attributeKind(key, v1 string) string {
	switch {
	case strings.HasPrefix(key, "on"):
		return "handler"
	case key == "href" || key == "src" || key == "action":
		return "address"
	case strings.HasPrefix(key, "data-") && (strings.HasPrefix(v1, "{") || strings.HasPrefix(v1, "[")) && json.Valid([]byte(v1)):
		return "json"
	}
	return ""
}

func (s *Scripts) sameCode(kind, v1, other string) []string {
	switch kind {
	case "json":
		return s.once(kind, v1, other, func() []string {
			if d := sameJSON(v1, other); d != "" {
				return []string{d}
			}
			return nil
		})
	case "script", "module", "handler":
		return s.same(kind, v1, other)
	case "address":
		if asSent(v1) == asSent(other) {
			return nil
		}
	}
	if v1 != other {
		at := 0
		a, b := []rune(v1), []rune(other)
		for at < len(a) && at < len(b) && a[at] == b[at] {
			at++
		}
		at = at / 40 * 40
		return []string{fmt.Sprintf("%s, v1 has %s", short(string(b[min(at, len(b)):])), short(string(a[at:])))}
	}
	return nil
}

func asSent(address string) string {
	var b strings.Builder
	for i := 0; i < len(address); i++ {
		if c := address[i]; c <= ' ' || c >= 0x7f || strings.IndexByte("\"'<>\\^`{|}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02x", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func sameJSON(v1, other string) string {
	if v1 == other && json.Valid([]byte(v1)) {
		return ""
	}
	if !json.Valid([]byte(v1)) || !json.Valid([]byte(other)) {
		return fmt.Sprintf("not JSON on both sides: %s, v1 has %s", short(other), short(v1))
	}
	a, b := json.NewDecoder(strings.NewReader(v1)), json.NewDecoder(strings.NewReader(other))
	a.UseNumber()
	b.UseNumber()
	last := ""
	for {
		x, errA := a.Token()
		y, errB := b.Token()
		if errA != nil || errB != nil {
			return ""
		}
		if !sameValue(x, y) {
			return fmt.Sprintf("JSON %T %v after %s, v1 has %T %v", y, short(fmt.Sprint(y)), short(last), x, short(fmt.Sprint(x)))
		}
		last = fmt.Sprint(x)
	}
}

func sameValue(x, y any) bool {
	a, okA := x.(json.Number)
	b, okB := y.(json.Number)
	if !okA || !okB {
		return x == y
	}
	if a == b {
		return true
	}
	if !strings.ContainsAny(string(a+b), ".eE") {
		return false
	}
	m, errA := a.Float64()
	n, errB := b.Float64()
	return errA == nil && errB == nil && m == n
}
