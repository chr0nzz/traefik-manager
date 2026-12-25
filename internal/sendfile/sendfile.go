package sendfile

import (
	"hash/adler32"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"golang.org/x/text/unicode/norm"
)

const NoMaxAge = -1

type File struct {
	Path    string
	Type    string
	Body    []byte
	ModTime time.Time
}

var (
	tokenName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	etagItem  = regexp.MustCompile(`^[\s,]*([Ww]/)?(?:"([^"]*)"|([^\s,"]+))\s*(?:,|$)`)
	wholeInt  = regexp.MustCompile(`^-?[0-9]+$`)
	looseDate = regexp.MustCompile(`(?i)^(?:[a-z]+,? *)?([0-9]{1,2})[ -]([a-z]{3})[ -]([0-9]{4}|[0-9]{2}) +([0-9]{1,2}):([0-9]{2})(?::([0-9]{2}))?(?: *([+-][0-9]{4}|[a-z]+))?`)
)

func Open(path string, max int64, ctype string) (File, error) {
	fd, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return File{}, err
	}
	defer fd.Close()
	st, err := fd.Stat()
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() {
		return File{}, fileio.ErrNotRegular
	}
	body, err := io.ReadAll(io.LimitReader(fd, max+1))
	if err != nil {
		return File{}, err
	}
	if int64(len(body)) > max {
		return File{}, fileio.ErrTooLarge
	}
	return File{Path: path, Type: ctype, Body: body, ModTime: st.ModTime()}, nil
}

func modified(t time.Time) (float64, time.Time) {
	f := float64(t.Unix()) + 1e-9*float64(t.Nanosecond())
	whole, frac := math.Modf(f)
	if frac < 0 {
		whole, frac = whole-1, frac+1
	}
	if math.RoundToEven(frac*1e6) >= 1e6 {
		whole++
	}
	return f, time.Unix(int64(whole), 0).UTC()
}

func (f Info) etag(mtime float64) string {
	return settings.PyStr(mtime) + "-" + strconv.FormatInt(f.Size, 10) + "-" + strconv.FormatUint(uint64(adler32.Checksum([]byte(f.Path))), 10)
}

type etags struct {
	star   bool
	strong map[string]bool
	weak   map[string]bool
}

func (e etags) any() bool { return e.star || len(e.strong) > 0 || len(e.weak) > 0 }

func (e etags) containsWeak(tag string) bool { return e.star || e.strong[tag] || e.weak[tag] }

func parseEtags(raw string) etags {
	e := etags{strong: map[string]bool{}, weak: map[string]bool{}}
	if raw == "*" {
		e.star = true
		return e
	}
	for raw != "" {
		m := etagItem.FindStringSubmatch(raw)
		if m == nil {
			break
		}
		if m[1] != "" {
			e.weak[m[2]+m[3]] = true
		} else {
			e.strong[m[2]+m[3]] = true
		}
		raw = raw[len(m[0]):]
	}
	return e
}

func parseDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	m := looseDate.FindStringSubmatch(raw)
	if m == nil {
		t, _ := time.Parse(time.ANSIC, raw)
		return t
	}
	month, err := time.Parse("Jan", strings.ToUpper(m[2][:1])+strings.ToLower(m[2][1:]))
	if err != nil {
		return time.Time{}
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	year := num(m[3])
	switch {
	case len(m[3]) == 2 && year < 69:
		year += 2000
	case len(m[3]) == 2:
		year += 1900
	}
	day, hour, minute, second := num(m[1]), num(m[4]), num(m[5]), num(m[6])
	zone := 0
	if z := m[7]; len(z) == 5 && (z[0] == '+' || z[0] == '-') {
		if zone = num(z[1:3])*3600 + num(z[3:])*60; z[0] == '-' {
			zone = -zone
		}
	}
	at := time.Date(year, month.Month(), day, hour, minute, second, 0, time.FixedZone("", zone))
	if at.Day() != day || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}
	}
	return at
}

type conditions struct {
	hasRange   bool
	satisfies  bool
	start, end int64

	hasIfRange   bool
	ifRangeDate  time.Time
	ifRangeTag   string
	modifiedFrom time.Time
	noneMatch    etags
	match        etags
}

func header(h http.Header, name string) (string, bool) {
	v, ok := h[name]
	return strings.Join(v, ","), ok
}

func parseConditions(h http.Header, size int64) conditions {
	var c conditions
	if raw, has := header(h, "Range"); has {
		c.hasRange = true
		c.start, c.end, c.satisfies = parseRange(raw, size)
	}
	if raw, has := header(h, "If-Range"); has {
		c.hasIfRange = true
		if c.ifRangeDate = parseDate(raw); c.ifRangeDate.IsZero() {
			c.ifRangeTag = bareTag(raw)
		}
	}
	raw, _ := header(h, "If-Modified-Since")
	c.modifiedFrom = parseDate(raw)
	raw, _ = header(h, "If-None-Match")
	c.noneMatch = parseEtags(raw)
	raw, _ = header(h, "If-Match")
	c.match = parseEtags(raw)
	return c
}

func bareTag(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && strings.EqualFold(raw[:2], "W/") {
		raw = raw[2:]
	}
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	return raw
}

func whole(raw string) (int64, bool) {
	if !wholeInt.MatchString(raw) {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil && strings.HasPrefix(raw, "-") {
		return -maxOffset, true
	}
	if err != nil {
		return maxOffset, true
	}
	return max(-maxOffset, min(n, maxOffset)), true
}

const maxOffset = int64(1) << 60

func parseRange(raw string, size int64) (start, end int64, satisfies bool) {
	units, list, found := strings.Cut(raw, "=")
	if !found {
		return 0, 0, false
	}
	items := strings.Split(list, ",")
	if len(items) != 1 || !strings.EqualFold(strings.TrimSpace(units), "bytes") {
		return 0, 0, false
	}
	item := strings.TrimSpace(items[0])
	from, to, dash := strings.Cut(item, "-")
	if !dash {
		return 0, 0, false
	}
	end = size
	ok := false
	if from == "" {
		if start, ok = whole(item); !ok {
			return 0, 0, false
		}
		start += size
	} else {
		if start, ok = whole(strings.TrimSpace(from)); !ok {
			return 0, 0, false
		}
		if to = strings.TrimSpace(to); to != "" {
			if end, ok = whole(to); !ok {
				return 0, 0, false
			}
			end++
		}
	}
	return start, min(end, size), start >= 0 && start < end && start < size
}

func (c conditions) unmodified(tag string, last time.Time, ifRange bool) bool {
	since := c.modifiedFrom
	if ifRange && !c.ifRangeDate.IsZero() {
		since = c.ifRangeDate
	}
	same := !since.IsZero() && !last.After(since)
	if ifRange && c.ifRangeTag != "" {
		return c.ifRangeTag == tag
	}
	if c.noneMatch.any() {
		same = c.noneMatch.containsWeak(tag)
	}
	if c.match.any() {
		same = !c.match.strong[tag]
	}
	return same
}

func Answer(r *http.Request, f File, maxAge int, now time.Time) gate.Reply {
	reply, part := Plan(r, Info{Path: f.Path, Type: f.Type, Size: int64(len(f.Body)), ModTime: f.ModTime}, maxAge, now)
	if part != nil {
		reply.Body = f.Body[part.From:part.To]
	}
	return reply
}

type Info struct {
	Path    string
	Type    string
	Size    int64
	ModTime time.Time
}

type Part struct{ From, To int64 }

func Plan(r *http.Request, f Info, maxAge int, now time.Time) (gate.Reply, *Part) {
	name := f.Path[strings.LastIndex(f.Path, "/")+1:]
	size := f.Size
	c := parseConditions(r.Header, size)
	mtime, last := modified(f.ModTime)
	tag := f.etag(mtime)
	h := http.Header{}
	h.Set("Content-Disposition", disposition(name))
	h.Set("Last-Modified", last.Format(http.TimeFormat))
	h.Set("Cache-Control", "no-cache")
	if maxAge >= 0 {
		h.Set("Cache-Control", "no-cache, max-age=0")
		if maxAge > 0 {
			h.Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAge))
		}
		h.Set("Expires", now.Add(time.Duration(maxAge)*time.Second).UTC().Format(http.TimeFormat))
	}
	h.Set("Etag", `"`+tag+`"`)
	h.Set("Accept-Ranges", "bytes")
	reply := gate.Reply{Status: http.StatusOK, Ctype: f.Type, Header: h}
	if size > 0 && c.hasRange && (!c.hasIfRange || c.unmodified(tag, last, true)) {
		total := strconv.FormatInt(size, 10)
		if !c.satisfies {
			reply = gate.HTMLError(http.StatusRequestedRangeNotSatisfiable, "Requested Range Not Satisfiable", "The server cannot provide the requested range.")
			reply.Header = http.Header{"Content-Range": {"bytes */" + total}}
			return reply, nil
		}
		h.Set("Content-Range", "bytes "+strconv.FormatInt(c.start, 10)+"-"+strconv.FormatInt(c.end-1, 10)+"/"+total)
		reply.Status = http.StatusPartialContent
		return reply, &Part{c.start, c.end}
	}
	if c.unmodified(tag, last, false) {
		if c.match.any() {
			reply.Status = http.StatusPreconditionFailed
			return reply, &Part{0, size}
		}
		reply.Status, reply.Ctype = http.StatusNotModified, ""
		h.Del("Last-Modified")
		return reply, nil
	}
	return reply, &Part{0, size}
}

func disposition(name string) string {
	plain, ascii := strings.Builder{}, true
	for _, r := range norm.NFKD.String(name) {
		if r < 0x80 {
			plain.WriteRune(r)
		}
	}
	for _, r := range name {
		ascii = ascii && r < 0x80
	}
	out := "inline; filename=" + quoted(plain.String())
	if !ascii {
		out += "; filename*=UTF-8''" + url.PathEscape(name)
	}
	return out
}

func quoted(name string) string {
	if tokenName.MatchString(name) {
		return name
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(name) + `"`
}
