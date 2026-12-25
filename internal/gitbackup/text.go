package gitbackup

import (
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/pyurl"
)

func Redact(text, token, remote string) string {
	if text == "" {
		return text
	}
	secrets := map[string]bool{}
	add := func(s string) {
		if s != "" {
			secrets[s] = true
			secrets[url.QueryEscape(s)] = true
			secrets[url.PathEscape(s)] = true
			if plain, err := url.PathUnescape(s); err == nil && plain != "" {
				secrets[plain] = true
			}
		}
	}
	add(token)
	if strings.Contains(remote, "://") {
		if login := pyurl.Login(strings.TrimSpace(remote)); login != "" {
			secrets[login] = true
			if _, pass, ok := strings.Cut(login, ":"); ok {
				add(pass)
			}
		}
	}
	list := make([]string, 0, len(secrets))
	for s := range secrets {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool {
		if len(list[i]) != len(list[j]) {
			return len(list[i]) > len(list[j])
		}
		return list[i] < list[j]
	})
	for _, s := range list {
		text = strings.ReplaceAll(text, s, "***")
	}
	return text
}

func subpart(b []byte) int {
	need, lo, hi := 0, byte(0x80), byte(0xbf)
	switch c := b[0]; {
	case c >= 0xc2 && c <= 0xdf:
		need = 1
	case c >= 0xe0 && c <= 0xef:
		need = 2
		if c == 0xe0 {
			lo = 0xa0
		} else if c == 0xed {
			hi = 0x9f
		}
	case c >= 0xf0 && c <= 0xf4:
		need = 3
		if c == 0xf0 {
			lo = 0x90
		} else if c == 0xf4 {
			hi = 0x8f
		}
	}
	n := 1
	for ; n <= need && n < len(b) && b[n] >= lo && b[n] <= hi; n++ {
		lo, hi = 0x80, 0xbf
	}
	return n
}

func pyText(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	for len(b) > 0 {
		c := b[0]
		switch {
		case c == '\r':
			out.WriteByte('\n')
			b = b[1:]
			if len(b) > 0 && b[0] == '\n' {
				b = b[1:]
			}
			continue
		case c < utf8.RuneSelf:
			out.WriteByte(c)
			b = b[1:]
			continue
		}
		if ru, size := utf8.DecodeRune(b); ru != utf8.RuneError || size > 1 {
			out.Write(b[:size])
			b = b[size:]
			continue
		}
		out.WriteString("\uFFFD")
		b = b[subpart(b):]
	}
	return out.String()
}

func pySpace(r rune) bool {
	switch {
	case r >= 0x09 && r <= 0x0d, r >= 0x1c && r <= 0x20, r == 0x85, r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a,
		r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000:
		return true
	}
	return false
}

func pyStrip(s string) string { return strings.TrimFunc(s, pySpace) }

func cleanMessage(msg string) string {
	msg = strings.ReplaceAll(strings.ToValidUTF8(msg, "\uFFFD"), "\x00", "")
	var out []string
	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimRight(line, " \t\r\v\f")
		if line == "" && (len(out) == 0 || out[len(out)-1] == "") {
			continue
		}
		out = append(out, line)
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}
