package i18n

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
)

const browserMark = "Used in the browser"

type poEntry struct {
	ctx      *string
	id       string
	idPlural *string
	str      string
	strs     map[int]string
	fuzzy    bool
	browser  bool
}

type catalog struct {
	singular map[string]string
	plural   map[string]map[int]string
	header   string
}

func ctxKey(ctx, id string) string { return ctx + "\x04" + id }

func (e *poEntry) key() string {
	if e.ctx != nil && *e.ctx != "" {
		return ctxKey(*e.ctx, e.id)
	}
	return e.id
}

func parseCatalog(r io.Reader) (*catalog, error) {
	c := &catalog{singular: map[string]string{}, plural: map[string]map[int]string{}}
	err := eachEntry(r, func(e *poEntry) {
		if e.fuzzy {
			return
		}
		switch key := e.key(); {
		case e.idPlural != nil:
			forms := map[int]string{}
			for i, s := range e.strs {
				if s == "" {
					if i == 0 {
						s = e.id
					} else {
						s = *e.idPlural
					}
				}
				forms[i] = s
			}
			if len(e.strs) > 0 && e.id != "" {
				c.plural[key] = forms
			}
		case key == "":
			c.header = e.str
		case e.str != "":
			c.singular[key] = e.str
		}
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

type template struct {
	read    bool
	browser map[string]bool
	plurals map[string][2]string
}

func readTemplate(path string) template {
	out := template{browser: map[string]bool{}, plurals: map[string][2]string{}}
	f, err := os.Open(path)
	if err != nil {
		return template{}
	}
	defer f.Close()
	err = eachEntry(f, func(e *poEntry) {
		if e.id == "" {
			return
		}
		if e.browser {
			out.browser[e.key()] = true
		}
		if e.idPlural != nil {
			out.plurals[e.key()] = [2]string{e.id, *e.idPlural}
		}
	})
	if err != nil {
		return template{}
	}
	out.read = true
	return out
}

func eachEntry(r io.Reader, use func(*poEntry)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var cur poEntry
	var field string
	started := false
	flush := func() {
		if started && field != "" {
			use(&cur)
		}
		cur = poEntry{}
		field = ""
		started = false
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#~") {
			continue
		}
		if strings.HasPrefix(line, "#") {
			if field != "" {
				flush()
			}
			if text, ok := strings.CutPrefix(line, "#."); ok && strings.TrimSpace(text) == browserMark {
				cur.browser = true
			}
			if strings.HasPrefix(line, "#,") {
				for _, f := range strings.Split(line[2:], ",") {
					if strings.TrimSpace(f) == "fuzzy" {
						cur.fuzzy = true
					}
				}
			}
			started = true
			continue
		}
		if strings.HasPrefix(line, "\"") {
			s, err := unquotePO(line)
			if err != nil {
				return err
			}
			switch {
			case field == "msgctxt":
				*cur.ctx += s
			case field == "msgid":
				cur.id += s
			case field == "msgid_plural":
				*cur.idPlural += s
			case field == "msgstr":
				cur.str += s
			case strings.HasPrefix(field, "msgstr["):
				n, _ := strconv.Atoi(field[7 : len(field)-1])
				cur.strs[n] += s
			}
			continue
		}
		key, rest, _ := strings.Cut(line, " ")
		s, err := unquotePO(strings.TrimSpace(rest))
		if err != nil {
			return err
		}
		switch {
		case key == "msgctxt":
			if field != "" {
				flush()
			}
			cur.ctx = &s
		case key == "msgid":
			if field != "" && field != "msgctxt" {
				flush()
			}
			cur.id = s
		case key == "msgid_plural":
			cur.idPlural = &s
		case key == "msgstr":
			cur.str = s
		case strings.HasPrefix(key, "msgstr[") && strings.HasSuffix(key, "]"):
			n, err := strconv.Atoi(key[7 : len(key)-1])
			if err != nil {
				return errors.New("po: bad index " + key)
			}
			if cur.strs == nil {
				cur.strs = map[int]string{}
			}
			cur.strs[n] = s
		default:
			return errors.New("po: unknown keyword " + key)
		}
		field = key
		started = true
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if field != "" {
		flush()
	}
	return nil
}

func unquotePO(s string) (string, error) {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return "", errors.New("po: bad string " + s)
	}
	inner := s[1 : len(s)-1]
	if !strings.Contains(inner, "\\") {
		return inner, nil
	}
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if c != '\\' || i+1 == len(inner) {
			b.WriteByte(c)
			continue
		}
		i++
		switch inner[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(inner[i])
		}
	}
	return b.String(), nil
}
