package pqlog

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	KeptDays   = 14
	dayFormat  = time.DateOnly
	passTime   = time.Minute
	passBytes  = int64(8 << 30)
	mostPacked = int64(2 << 30)
	longLine   = 1 << 20
	mostFiles  = 60
	mostRoutes = 3000
	mostKinds  = 60
)

type Device struct {
	N    int64 `json:"n"`
	OK   bool  `json:"ok,omitempty"`
	Real int64 `json:"real,omitempty"`
}

type RouteDay struct {
	PQ      int64              `json:"pq"`
	Classic int64              `json:"classic"`
	Other   int64              `json:"other"`
	Home    map[string]*Device `json:"home,omitempty"`
	Away    map[string]*Device `json:"away,omitempty"`
	Bots    int64              `json:"bots,omitempty"`
	Search  int64              `json:"search,omitempty"`
}

type Daily struct {
	Days    map[string]map[string]*RouteDay `json:"days"`
	Bots    map[string]int64                `json:"bots"`
	Was     map[string]int64                `json:"was,omitempty"`
	Left    map[string]int64                `json:"left"`
	All     map[string]int64                `json:"all"`
	Agents  bool                            `json:"agents"`
	Filling bool                            `json:"filling"`
}

func NewDaily() *Daily {
	return &Daily{Days: map[string]map[string]*RouteDay{}, Bots: map[string]int64{}, Was: map[string]int64{}, Left: map[string]int64{}, All: map[string]int64{}}
}

func (d *Daily) row(day, route string) *RouteDay {
	routes := d.Days[day]
	if routes == nil {
		routes = map[string]*RouteDay{}
		d.Days[day] = routes
	}
	r := routes[route]
	if r == nil && len(routes) < mostRoutes {
		r = &RouteDay{}
		routes[route] = r
	}
	return r
}

func (r *RouteDay) device(code string, home bool) *Device {
	list := &r.Away
	if home {
		list = &r.Home
	}
	if *list == nil {
		*list = map[string]*Device{}
	}
	d := (*list)[code]
	if d == nil {
		if len(*list) >= mostKinds {
			code = unknownDevice
			if d = (*list)[code]; d != nil {
				return d
			}
		}
		d = &Device{}
		(*list)[code] = d
	}
	return d
}

func (d *Daily) perDay() []map[string]int64 {
	return []map[string]int64{d.Bots, d.Was, d.Left, d.All}
}

func (d *Daily) join(o *Daily, join func(a, b int64) int64) {
	for day, routes := range o.Days {
		for name, r := range routes {
			mine := d.row(day, name)
			if mine == nil || r == nil {
				continue
			}
			mine.PQ, mine.Classic, mine.Other = join(mine.PQ, r.PQ), join(mine.Classic, r.Classic), join(mine.Other, r.Other)
			mine.Bots, mine.Search = join(mine.Bots, r.Bots), join(mine.Search, r.Search)
			for _, home := range []bool{true, false} {
				list := r.Away
				if home {
					list = r.Home
				}
				for code, x := range list {
					if x != nil {
						m := mine.device(code, home)
						m.N, m.OK, m.Real = join(m.N, x.N), m.OK || x.OK, join(m.Real, x.Real)
					}
				}
			}
		}
	}
	for i, list := range o.perDay() {
		mine := d.perDay()[i]
		for day, n := range list {
			mine[day] = join(mine[day], n)
		}
	}
	d.Agents = d.Agents || o.Agents
}

func (d *Daily) Add(o *Daily)  { d.join(o, func(a, b int64) int64 { return a + b }) }
func (d *Daily) Keep(o *Daily) { d.join(o, func(a, b int64) int64 { return max(a, b) }) }

func (d *Daily) Trim(now time.Time) {
	from, to := now.UTC().AddDate(0, 0, 1-KeptDays).Format(dayFormat), now.UTC().Format(dayFormat)
	old := func(day string) bool { return len(day) != len(dayFormat) || day < from || day > to }
	for day := range d.Days {
		if old(day) {
			delete(d.Days, day)
		}
	}
	for _, list := range d.perDay() {
		maps.DeleteFunc(list, func(day string, _ int64) bool { return old(day) })
	}
}

type dayReader struct {
	*Daily
	clock    tally
	from, to int64
}

func (d *dayReader) line(line []byte) {
	var e entry
	if line = bytes.TrimSpace(line); len(line) == 0 || !isObject(line) || !scan(line, &e) {
		return
	}
	at := d.clock.seconds(e.at)
	if at < d.from || at > d.to || len(e.curve) == 0 && len(e.version) == 0 && string(e.scheme) != "https" || e.ownTest() {
		return
	}
	day := time.Unix(at, 0).UTC().Format(dayFormat)
	d.Agents = d.Agents || len(e.agent) > 0
	d.All[day]++
	home, status, how := atHome(e.client), string(e.status), e.judged()
	if how == leftOut {
		d.Left[day]++
	}
	if len(e.router) > maxName+maxLabel || len(e.router) == 0 && (how == leftOut || e.stray()) {
		return
	}
	name := unquoted(e.router)
	if point := unquoted(e.entryPoint); point != "" {
		name = strings.TrimPrefix(name, point+conflict)
	}
	r := d.row(day, name)
	if r == nil {
		return
	}
	if how == leftOut {
		r.Bots++
		return
	}
	k := kindOf(unquoted(e.curve[:min(len(e.curve), maxLabel)]))
	if len(e.curve) == 0 && bytes.HasPrefix(e.cipher, []byte("TLS_RSA_WITH_")) {
		k = classic
	}
	switch k {
	case postQuantum:
		r.PQ++
		return
	case unknownKind:
		r.Other++
		return
	}
	if how == searchEngine {
		r.Search++
		return
	}
	r.Classic++
	code := deviceOf(e.agent)
	x := r.device(code, home)
	x.N++
	if ok := strings.HasPrefix(status, "2") || strings.HasPrefix(status, "3") || status == "101"; ok {
		x.OK = true
		if !strings.HasPrefix(status, "3") && (code == monitor || realUse(e.path)) {
			x.Real++
		}
	}
}

func realUse(path []byte) bool {
	path, _, _ = bytes.Cut(path, []byte("?"))
	text := strings.Trim(strings.ToLower(string(path[:min(len(path), 200)])), "/")
	switch head, _, _ := strings.Cut(text, "/"); head {
	case "", "login", "signin", "sign-in", "auth", "robots.txt", "favicon.ico", "sitemap.xml", ".well-known":
		return false
	}
	switch filepath.Ext(text) {
	case ".css", ".js", ".mjs", ".map", ".ico", ".svg", ".woff", ".woff2", ".ttf", ".webmanifest":
		return false
	}
	return true
}

type dayFile struct {
	info os.FileInfo
	end  int64
	mark [printBytes]byte
	size int
	done bool
	*Daily
}

type Days struct {
	mu    sync.Mutex
	busy  bool
	files []*dayFile
	shown *Daily
	path  string
	last  time.Time
	Time  time.Duration
	Bytes int64
	Most  int64
}

var errLimit = errors.New("the limit of this pass is reached")

func (c *Days) Ask(path string, now time.Time) *Daily {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.busy && (c.path != path || now.Sub(c.last) >= passTime || now.Before(c.last)) {
		c.busy = true
		if c.path != path {
			c.files, c.shown = nil, nil
		}
		c.path, c.last = path, now
		go c.pass(path, now)
	}
	out := NewDaily()
	if c.shown != nil {
		out.Add(c.shown)
		out.Filling = c.shown.Filling
	} else {
		out.Filling = true
	}
	return out
}

func (c *Days) pass(path string, now time.Time) {
	all, files := c.Read(context.Background(), path, now)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy = false; c.path == path {
		c.files, c.shown = files, all
	}
}

func (c *Days) Read(ctx context.Context, path string, now time.Time) (*Daily, []*dayFile) {
	left, until := c.Bytes, time.Now().Add(passTime)
	if left <= 0 {
		left = passBytes
	}
	if c.Time > 0 {
		until = time.Now().Add(c.Time)
	}
	all, kept, from := NewDaily(), []*dayFile{}, now.UTC().AddDate(0, 0, 1-KeptDays).Truncate(24*time.Hour)
	for i, name := range append([]string{path}, rotatedFiles(path)...) {
		f, err := c.open(name, i > 0)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil || i > 0 && st.ModTime().Before(from) {
			f.Close()
			continue
		}
		m := c.known(f, st)
		if !m.done || st.Size() != m.info.Size() {
			r := &dayReader{Daily: m.Daily, from: from.Unix(), to: now.Unix() + 60}
			if err := m.read(ctx, f, st, r, &left, until, strings.HasSuffix(name, ".gz"), c.most()); err != nil {
				all.Filling = true
			}
			m.info = st
		}
		f.Close()
		kept = append(kept, m)
		all.Add(m.Daily)
	}
	all.Trim(now)
	return all, kept
}

func (c *Days) most() int64 {
	if c.Most > 0 {
		return c.Most
	}
	return mostPacked
}

func (c *Days) open(name string, beside bool) (*os.File, error) {
	if beside {
		if st, err := os.Lstat(name); err != nil || !st.Mode().IsRegular() {
			return nil, cmp.Or(err, os.ErrInvalid)
		}
	}
	f, _, err := fileio.OpenRegular(name)
	return f, err
}

func (c *Days) known(f *os.File, st os.FileInfo) *dayFile {
	for _, m := range c.files {
		if os.SameFile(m.info, st) && st.Size() >= m.end && m.same(f) {
			return m
		}
	}
	return &dayFile{info: st, Daily: NewDaily()}
}

func (m *dayFile) same(f io.ReaderAt) bool {
	b := make([]byte, m.size)
	n, _ := f.ReadAt(b, 0)
	return n == m.size && bytes.Equal(b, m.mark[:m.size])
}

func (m *dayFile) read(ctx context.Context, f *os.File, st os.FileInfo, d *dayReader, left *int64, until time.Time, packed bool, most int64) error {
	m.size, _ = f.ReadAt(m.mark[:min(int64(printBytes), st.Size())], 0)
	var from io.Reader = io.NewSectionReader(f, m.end, st.Size()-m.end)
	if packed {
		if m.done || m.end > 0 {
			return nil
		}
		z, err := gzip.NewReader(io.LimitReader(f, st.Size()))
		if err != nil {
			m.done, m.end = true, st.Size()
			return nil
		}
		defer z.Close()
		from = io.LimitReader(z, most)
	}
	in, skip := bufio.NewReaderSize(from, longLine), false
	for n := 0; ; n++ {
		if n%1000 == 0 && (time.Now().After(until) || ctx.Err() != nil) || *left <= 0 {
			if packed {
				m.done, m.end = true, st.Size()
			}
			return errLimit
		}
		line, err := in.ReadSlice('\n')
		*left -= int64(len(line))
		switch {
		case err == nil:
			if !skip {
				d.line(line)
			}
			skip = false
		case errors.Is(err, bufio.ErrBufferFull):
			skip = true
		default:
			if packed {
				m.done, m.end = true, st.Size()
			}
			return nil
		}
		if !packed {
			m.end += int64(len(line))
		}
	}
}

func rotatedFiles(path string) (out []string) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(mostNames)
	base := filepath.Base(path)
	stem, ext := strings.TrimSuffix(base, filepath.Ext(base)), filepath.Ext(base)
	for _, name := range names {
		plain := strings.TrimSuffix(name, ".gz")
		rest, older := strings.CutPrefix(plain, base)
		if !older && ext != "" {
			if rest, older = strings.CutPrefix(plain, stem); older {
				rest, older = strings.CutSuffix(rest, ext)
			}
		}
		if older && len(rest) > 1 && strings.ContainsRune(".-_", rune(rest[0])) && rest[1] >= '0' && rest[1] <= '9' {
			out = append(out, filepath.Join(filepath.Dir(path), name))
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		x, err1 := os.Lstat(a)
		y, err2 := os.Lstat(b)
		if err1 != nil || err2 != nil {
			return strings.Compare(a, b)
		}
		return y.ModTime().Compare(x.ModTime())
	})
	return out[:min(len(out), mostFiles)]
}
