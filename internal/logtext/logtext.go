package logtext

import (
	"bytes"
	"fmt"
	"io"
	"unicode"
	"unicode/utf8"
)

type Writer struct{ Out io.Writer }

func (w Writer) Write(b []byte) (int, error) {
	if _, err := w.Out.Write(OneLine(b)); err != nil {
		return 0, err
	}
	return len(b), nil
}

func OneLine(b []byte) []byte {
	text := bytes.TrimSuffix(b, []byte("\n"))
	out := make([]byte, 0, len(b))
	for len(text) > 0 {
		r, n := utf8.DecodeRune(text)
		switch {
		case r == '\n':
			out = append(out, `\n`...)
		case r == '\r':
			out = append(out, `\r`...)
		case r == '\t':
			out = append(out, `\t`...)
		case r == utf8.RuneError && n == 1:
			out = fmt.Appendf(out, `\x%02x`, text[0])
		case unicode.IsControl(r):
			out = fmt.Appendf(out, `\x%02x`, r)
		case r == '\u2028' || r == '\u2029':
			out = fmt.Appendf(out, `\u%04x`, r)
		default:
			out = append(out, text[:n]...)
		}
		text = text[n:]
	}
	return append(out, '\n')
}
