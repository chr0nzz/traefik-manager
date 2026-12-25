package crowdsec

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const maxDuration = 64

var (
	durationUnits = map[string]float64{"ns": 1e-9, "us": 1e-6, "\u00b5s": 1e-6, "\u03bcs": 1e-6, "ms": 1e-3, "s": 1, "m": 60, "h": 3600}
	durationPart  = regexp.MustCompile("^([0-9]+(?:\\.[0-9]*)?|\\.[0-9]+)(ns|us|\u00b5s|\u03bcs|ms|s|m|h)")
	isoTime       = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}).(\d{2}:\d{2})(:\d{2})?(?:[.,](\d+))?([+-])(\d{2})(?::?(\d{2})(?::?(\d{2}))?)?$`)
)

func durationSeconds(v any) (float64, bool) {
	raw, ok := v.(string)
	if !ok {
		return 0, false
	}
	s := settings.PyStrip(raw)
	if s == "" || utf8.RuneCountInString(s) > maxDuration {
		return 0, false
	}
	sign := 1.0
	if s[0] == '+' || s[0] == '-' {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	if s == "0" {
		return 0, true
	}
	if s == "" {
		return 0, false
	}
	total := 0.0
	for s != "" {
		m := durationPart.FindStringSubmatch(s)
		if m == nil {
			return 0, false
		}
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			return 0, false
		}
		total += n * durationUnits[m[2]]
		s = s[len(m[0]):]
	}
	total *= sign
	return total, !math.IsInf(total, 0) && !math.IsNaN(total)
}

func parseMoment(raw string) (time.Time, bool) {
	m := isoTime.FindStringSubmatch(strings.ReplaceAll(raw, "Z", "+00:00"))
	if m == nil || (m[4] != "" && m[3] == "") {
		return time.Time{}, false
	}
	seconds := m[3]
	if seconds == "" {
		seconds = ":00"
	}
	t, err := time.Parse("2006-01-02 15:04:05", m[1]+" "+m[2]+seconds)
	if err != nil || t.Year() < 1 {
		return time.Time{}, false
	}
	if m[4] != "" {
		us, _ := strconv.Atoi((m[4] + "000000")[:6])
		t = t.Add(time.Duration(us) * time.Microsecond)
	}
	part := func(s string) time.Duration { n, _ := strconv.Atoi(s); return time.Duration(n) }
	h, mi, sec := part(m[6]), part(m[7]), part(m[8])
	off := h*time.Hour + mi*time.Minute + sec*time.Second
	if h > 23 || mi > 59 || sec > 59 {
		return time.Time{}, false
	}
	if m[5] == "-" {
		off = -off
	}
	return t.Add(-off), true
}

func seconds(t time.Time) float64 { return float64(t.UnixMicro()) / 1e6 }

func moment(f float64) time.Time { return time.UnixMicro(int64(math.RoundToEven(f * 1e6))) }
