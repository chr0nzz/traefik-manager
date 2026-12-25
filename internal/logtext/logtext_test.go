package logtext

import (
	"bytes"
	"log"
	"testing"
)

func TestOneMessageIsOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                   "plain",
		"a\nb\r\tc":               `a\nb\r\tc`,
		"x\u0085y\u2028z\u2029":   `x\x85y\u2028z\u2029`,
		"bad \xff byte \x1b[31m":  `bad \xff byte \x1b[31m`,
		"M\u00fcnchen \U0001f7e2": "M\u00fcnchen \U0001f7e2",
	} {
		var out bytes.Buffer
		log.New(Writer{&out}, "", 0).Print(in)
		if out.String() != want+"\n" {
			t.Errorf("%q: %q, want %q", in, out.String(), want)
		}
	}
}
