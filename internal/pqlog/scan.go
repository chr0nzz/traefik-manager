package pqlog

import (
	"bytes"
	"encoding/json"
	"strings"
)

type entry struct {
	router, entryPoint, curve, version, cipher, scheme, status, at, agent, client, path []byte
}

func (e *entry) set(key, value []byte) {
	switch string(key) {
	case "RouterName":
		e.router = value
	case "entryPointName", "EntryPointName":
		e.entryPoint = value
	case "TLSCurve":
		e.curve = value
	case "TLSVersion":
		e.version = value
	case "TLSCipher":
		e.cipher = value
	case "DownstreamStatus":
		e.status = value
	case "RequestScheme":
		e.scheme = value
	case "request_User-Agent":
		e.agent = value
	case "ClientHost":
		e.client = value
	case "RequestPath":
		e.path = value
	case "StartUTC":
		e.at = value
	case "time":
		if e.at == nil {
			e.at = value
		}
	}
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

func stringEnd(b []byte, from int) int {
	for i := from; ; {
		q := bytes.IndexByte(b[i:], '"')
		if q < 0 {
			return -1
		}
		i += q
		slashes := 0
		for k := i - 1; k >= from && b[k] == '\\'; k-- {
			slashes++
		}
		if slashes%2 == 0 {
			return i
		}
		i++
	}
}

func nestedEnd(b []byte, i int) int {
	depth := 0
	for ; i < len(b); i++ {
		switch b[i] {
		case '"':
			if i = stringEnd(b, i+1); i < 0 {
				return -1
			}
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

func plainEnd(b []byte, i int) int {
	from := i
	for i < len(b) && (b[i] >= '0' && b[i] <= '9' || b[i] >= 'a' && b[i] <= 'z' || b[i] == '-' || b[i] == '+' || b[i] == '.' || b[i] == 'E') {
		i++
	}
	if i == from {
		return -1
	}
	return i
}

func isObject(line []byte) bool {
	i := skipSpace(line, 0)
	return i < len(line) && line[i] == '{'
}

func scan(line []byte, e *entry) bool {
	i := skipSpace(line, 0) + 1
	for first := true; ; first = false {
		if i = skipSpace(line, i); i >= len(line) {
			return false
		}
		if line[i] == '}' && first {
			return skipSpace(line, i+1) == len(line)
		}
		if line[i] != '"' {
			return false
		}
		end := stringEnd(line, i+1)
		if end < 0 {
			return false
		}
		key := line[i+1 : end]
		if i = skipSpace(line, end+1); i >= len(line) || line[i] != ':' {
			return false
		}
		if i = skipSpace(line, i+1); i >= len(line) {
			return false
		}
		switch line[i] {
		case '"':
			if end = stringEnd(line, i+1); end < 0 {
				return false
			}
			e.set(key, line[i+1:end])
			i = end + 1
		case '{', '[':
			if i = nestedEnd(line, i); i < 0 {
				return false
			}
			i++
		default:
			from := i
			if i = plainEnd(line, i); i < 0 {
				return false
			}
			if string(key) == "DownstreamStatus" {
				e.set(key, line[from:i])
			}
		}
		if i = skipSpace(line, i); i >= len(line) {
			return false
		}
		if line[i] == '}' {
			return skipSpace(line, i+1) == len(line)
		}
		if line[i] != ',' {
			return false
		}
		i++
	}
}

func unquoted(raw []byte) string {
	if bytes.IndexByte(raw, '\\') < 0 {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	var s string
	if json.Unmarshal(append(append([]byte{'"'}, raw...), '"'), &s) != nil {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	return s
}
