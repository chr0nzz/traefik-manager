package confirm

import (
	"time"
	"unicode/utf8"
)

type Stamp struct {
	t time.Time
}

func (s Stamp) Seconds() float64 {
	micro := s.t.Unix()*1_000_000 + int64(s.t.Nanosecond()/1000)
	return float64(micro) / 1e6
}

func digits(s string, n int) (int, bool) {
	if len(s) < n {
		return 0, false
	}
	v := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + int(c-'0')
	}
	return v, true
}

func FromISOFormat(s string, loc *time.Location) (Stamp, bool) {
	var y, mo, d int
	var rest string
	switch {
	case len(s) >= 10 && s[4] == '-' && s[7] == '-':
		var a, b, c bool
		y, a = digits(s, 4)
		mo, b = digits(s[5:], 2)
		d, c = digits(s[8:], 2)
		if !a || !b || !c {
			return Stamp{}, false
		}
		rest = s[10:]
	case len(s) >= 8 && s[4] != '-' && s[4] != 'W':
		var a, b, c bool
		y, a = digits(s, 4)
		mo, b = digits(s[4:], 2)
		d, c = digits(s[6:], 2)
		if !a || !b || !c {
			return Stamp{}, false
		}
		rest = s[8:]
	default:
		return Stamp{}, false
	}
	if y < 1 || mo < 1 || mo > 12 || d < 1 || d > daysIn(y, mo) {
		return Stamp{}, false
	}
	h, mi, sec, micro := 0, 0, 0, 0
	zone := loc
	naive := true
	if rest != "" {
		_, size := utf8.DecodeRuneInString(rest)
		var ok bool
		h, mi, sec, micro, rest, ok = clock(rest[size:])
		if !ok {
			return Stamp{}, false
		}
		if rest != "" {
			off, ok := offset(rest)
			if !ok {
				return Stamp{}, false
			}
			zone = time.FixedZone("", 0)
			naive = false
			t := time.Date(y, time.Month(mo), d, h, mi, sec, micro*1000, time.UTC).Add(-off)
			return Stamp{t: t.In(zone)}, true
		}
	}
	t := time.Date(y, time.Month(mo), d, h, mi, sec, micro*1000, zone)
	if naive && y == 1 && mo == 1 && d == 1 {
		return Stamp{}, false
	}
	return Stamp{t: t}, true
}

func daysIn(y, m int) int {
	return time.Date(y, time.Month(m)+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func clock(s string) (h, mi, sec, micro int, rest string, ok bool) {
	var good bool
	if h, good = digits(s, 2); !good || h > 24 {
		return
	}
	s = s[2:]
	basic := len(s) > 0 && s[0] >= '0' && s[0] <= '9'
	part := func(max int) (int, bool) {
		if basic {
			if len(s) == 0 || s[0] < '0' || s[0] > '9' {
				return 0, false
			}
		} else {
			if len(s) == 0 || s[0] != ':' {
				return 0, false
			}
			s = s[1:]
		}
		v, ok := digits(s, 2)
		if !ok || v > max {
			return -1, false
		}
		s = s[2:]
		return v, true
	}
	done := func() (int, int, int, int, string, bool) {
		if h == 24 && (mi != 0 || sec != 0 || micro != 0) {
			return 0, 0, 0, 0, "", false
		}
		return h, mi, sec, micro, s, true
	}
	var v int
	if v, good = part(59); !good {
		if v < 0 {
			return
		}
		return done()
	}
	mi = v
	if v, good = part(59); !good {
		if v < 0 {
			return
		}
		return done()
	}
	sec = v
	if len(s) > 0 && (s[0] == '.' || s[0] == ',') {
		n := 1
		for n < len(s) && s[n] >= '0' && s[n] <= '9' {
			n++
		}
		frac := s[1:n]
		if len(frac) == 0 {
			return
		}
		for i := 0; i < 6; i++ {
			micro *= 10
			if i < len(frac) {
				micro += int(frac[i] - '0')
			}
		}
		s = s[n:]
	}
	return done()
}

func offset(s string) (time.Duration, bool) {
	if s == "Z" {
		return 0, true
	}
	if s[0] != '+' && s[0] != '-' {
		return 0, false
	}
	sign := time.Duration(1)
	if s[0] == '-' {
		sign = -1
	}
	h, mi, sec, micro, rest, ok := clock(s[1:])
	if !ok || rest != "" || h > 23 {
		return 0, false
	}
	d := time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(sec)*time.Second +
		time.Duration(micro)*time.Microsecond
	return sign * d, true
}
