package logtail

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	chunk    = 65536
	MaxBytes = 20 << 20
	spaces   = " \t\n\r\x0b\x0c"
)

type tail struct {
	limit, most int64
	used        int64
	done        bool
	out         []string
}

func (t *tail) emit(raw []byte) {
	if len(bytes.Trim(raw, spaces)) == 0 {
		return
	}
	line := strings.TrimRightFunc(decode(raw), settings.PyIsSpace)
	n := cost(line)
	if t.used+n > t.most {
		t.done = true
		return
	}
	t.used += n
	t.out = append(t.out, line)
	t.done = int64(len(t.out)) >= t.limit
}

func cost(line string) int64 {
	n := int64(0)
	for _, r := range line {
		switch {
		case r == '"' || r == '\\' || r == '\n' || r == '\r' || r == '\t' || r == '\f' || r == '\b':
			n += 2
		case r >= 0x20 && r <= 0x7e:
			n++
		case r > 0xffff:
			n += 12
		default:
			n += 6
		}
	}
	return n
}

func decode(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var b strings.Builder
	b.Grow(len(raw) + 16)
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		if r != utf8.RuneError || size > 1 {
			b.Write(raw[:size])
			raw = raw[size:]
			continue
		}
		b.WriteRune(utf8.RuneError)
		raw = raw[badPrefix(raw):]
	}
	return b.String()
}

func badPrefix(raw []byte) int {
	low, high, need := byte(0x80), byte(0xbf), 0
	switch c := raw[0]; {
	case c >= 0xc2 && c <= 0xdf:
		need = 1
	case c >= 0xe0 && c <= 0xef:
		need = 2
		if c == 0xe0 {
			low = 0xa0
		} else if c == 0xed {
			high = 0x9f
		}
	case c >= 0xf0 && c <= 0xf4:
		need = 3
		if c == 0xf0 {
			low = 0x90
		} else if c == 0xf4 {
			high = 0x8f
		}
	}
	n := 1
	for ; n <= need && n < len(raw) && raw[n] >= low && raw[n] <= high; n++ {
		low, high = 0x80, 0xbf
	}
	return n
}

func Lines(f io.ReaderAt, size, limit, most int64) ([]string, error) {
	t := &tail{limit: limit, most: most, done: limit < 1}
	var carry [][]byte
	carried := int64(0)
	join := func() []byte {
		if len(carry) == 1 {
			return carry[0]
		}
		whole := make([]byte, 0, carried)
		for i := len(carry) - 1; i >= 0; i-- {
			whole = append(whole, carry[i]...)
		}
		return whole
	}
	for pos := size; pos > 0 && !t.done; {
		n := min(int64(chunk), pos)
		pos -= n
		block := make([]byte, n)
		got, err := f.ReadAt(block, pos)
		if err != nil && err != io.EOF {
			return nil, err
		}
		block = block[:got]
		end := bytes.LastIndexByte(block, '\n')
		if end < 0 {
			carry = append(carry, block)
			carried += int64(len(block))
			t.done = carried > most
			continue
		}
		carry = append(carry, block[end+1:])
		carried += int64(len(block) - end - 1)
		t.emit(join())
		for !t.done {
			start := bytes.LastIndexByte(block[:end], '\n')
			if start < 0 {
				break
			}
			t.emit(block[start+1 : end])
			end = start
		}
		carry, carried = [][]byte{block[:end]}, int64(end)
	}
	if !t.done && carried > 0 {
		t.emit(join())
	}
	for i, j := 0, len(t.out)-1; i < j; i, j = i+1, j-1 {
		t.out[i], t.out[j] = t.out[j], t.out[i]
	}
	return t.out, nil
}
