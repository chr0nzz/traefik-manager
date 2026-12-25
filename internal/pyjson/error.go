package pyjson

import (
	"bytes"
	"strconv"
	"strings"
)

func Error(raw []byte) string {
	pos := 0
	for pos < len(raw) && strings.IndexByte(" \t\n\r", raw[pos]) >= 0 {
		pos++
	}
	if pos < len(raw) {
		ch := raw[pos]
		rest := raw[pos:]
		starts := ch == '{' || ch == '[' || ch == '"' || ch == '-' || (ch >= '0' && ch <= '9') ||
			bytes.HasPrefix(rest, []byte("true")) || bytes.HasPrefix(rest, []byte("false")) || bytes.HasPrefix(rest, []byte("null")) ||
			bytes.HasPrefix(rest, []byte("NaN")) || bytes.HasPrefix(rest, []byte("Infinity"))
		if starts {
			return ""
		}
	}
	line := bytes.Count(raw[:pos], []byte("\n")) + 1
	col := pos + 1
	if i := bytes.LastIndexByte(raw[:pos], '\n'); i >= 0 {
		col = pos - i
	}
	return "Expecting value: line " + strconv.Itoa(line) + " column " + strconv.Itoa(col) + " (char " + strconv.Itoa(pos) + ")"
}
