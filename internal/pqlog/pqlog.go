package pqlog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	window     = 2 << 20
	mostBytes  = 1 << 30
	mostTime   = 3 * time.Second
	lineBytes  = 64 << 20
	lineTime   = time.Second
	printBytes = 512
	mostNames  = 5000

	StoppedBySize = "size"
	StoppedByTime = "time"
)

var errChanged = errors.New("the access log changed while it was read")

type Counter struct {
	once sync.Once
	turn chan struct{}
	seen *memory

	lineTurn chan struct{}
	last     *lastLines

	window, bytes, lineBytes int64
	time, lineTime           time.Duration
}

type lastLines struct {
	file  os.FileInfo
	lines int64
	rep   Report
}

func (l *lastLines) still(st os.FileInfo, lines int64) bool {
	return l != nil && l.lines == lines && os.SameFile(l.file, st) && l.file.Size() == st.Size() && l.file.ModTime().Equal(st.ModTime())
}

type memory struct {
	file       os.FileInfo
	start, end int64
	skipping   bool
	stopped    string
	print      [sha256.Size]byte
	*tally
}

func New() *Counter {
	c := &Counter{}
	c.once.Do(c.ready)
	return c
}

func (c *Counter) ready() {
	c.turn, c.lineTurn = make(chan struct{}, 1), make(chan struct{}, 1)
	c.window, c.bytes, c.time, c.lineBytes, c.lineTime = window, mostBytes, mostTime, lineBytes, lineTime
}

func (c *Counter) Answer(ctx context.Context, path string, lines int64, version func() string) map[string]any {
	if path == "" {
		return Unknown(NoPath).Body()
	}
	rep, err := c.Count(ctx, path, lines)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		rep = Unknown(NoPath)
	case err != nil:
		rep = Unknown(Unreadable)
	}
	out := rep.Judge(version).Body()
	out["rotated"] = rotated(path)
	return out
}

func rotated(path string) bool {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer dir.Close()
	names, _ := dir.Readdirnames(mostNames)
	return slices.ContainsFunc(names, func(name string) bool {
		rest, older := strings.CutPrefix(name, filepath.Base(path))
		return older && len(rest) > 1 && strings.ContainsRune(".-_", rune(rest[0])) && rest[1] >= '0' && rest[1] <= '9'
	})
}

type run struct {
	f     io.ReaderAt
	buf   []byte
	left  int64
	until time.Time
}

func (r *run) window() int64 { return int64(len(r.buf)) }

func (r *run) read(from, to int64) ([]byte, error) {
	b := r.buf[:to-from]
	n, err := r.f.ReadAt(b, from)
	if n < len(b) {
		if err == nil || err == io.EOF {
			err = errChanged
		}
		return nil, err
	}
	r.left -= int64(n)
	return b, nil
}

func (r *run) stop() string {
	switch {
	case r.left <= 0:
		return StoppedBySize
	case !time.Now().Before(r.until):
		return StoppedByTime
	}
	return ""
}

func (c *Counter) Count(ctx context.Context, path string, lines int64) (*Report, error) {
	c.once.Do(c.ready)
	turn, count := c.turn, c.count
	if lines > 0 {
		turn, count = c.lineTurn, func(path string) (*Report, error) { return c.countLines(path, lines) }
	}
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for try := 0; ; try++ {
		rep, err := count(path)
		if !errors.Is(err, errChanged) || try == 2 {
			return rep, err
		}
	}
}

func (c *Counter) countLines(path string, lines int64) (*Report, error) {
	f, st, err := fileio.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !c.last.still(st, lines) {
		m := &memory{file: st, tally: newTally()}
		if err := m.back(c.start(f, st, c.lineBytes, c.lineTime), st.Size(), lines); err != nil {
			return nil, err
		}
		c.last = &lastLines{file: st, lines: lines, rep: *m.report(st.Size())}
	}
	rep := c.last.rep
	return &rep, nil
}

func (c *Counter) start(f io.ReaderAt, st os.FileInfo, most int64, wait time.Duration) *run {
	return &run{f: f, buf: make([]byte, min(c.window, max(st.Size(), printBytes))), left: most, until: time.Now().Add(wait)}
}

func (c *Counter) count(path string) (*Report, error) {
	f, st, err := fileio.OpenRegular(path)
	if err != nil {
		if !errors.Is(err, fs.ErrPermission) {
			c.seen = nil
		}
		return nil, err
	}
	defer f.Close()
	r := c.start(f, st, c.bytes, c.time)
	m := c.seen
	if m != nil && !m.follows(r, st, c.bytes) {
		m = nil
	}
	c.seen = nil
	if m == nil {
		m = &memory{file: st, tally: newTally()}
		err = m.back(r, st.Size(), 0)
	} else {
		err = m.forward(r, st.Size())
	}
	if err != nil {
		return nil, err
	}
	if m.print, err = m.fingerprint(r); err != nil {
		return nil, err
	}
	c.seen = m
	return m.report(st.Size()), nil
}

func (m *memory) follows(r *run, st os.FileInfo, most int64) bool {
	if !os.SameFile(m.file, st) || st.Size() < m.end || st.Size()-m.end > most {
		return false
	}
	now, err := m.fingerprint(r)
	return err == nil && now == m.print
}

func (m *memory) fingerprint(r *run) (out [sha256.Size]byte, err error) {
	b := make([]byte, min(m.end, printBytes))
	if n, err := r.f.ReadAt(b, m.end-int64(len(b))); n < len(b) {
		if err == nil || err == io.EOF {
			err = errChanged
		}
		return out, err
	}
	return sha256.Sum256(b), nil
}

func (m *memory) back(r *run, size, lines int64) error {
	open, long := true, false
	to := size
	for to > 0 && m.stopped == "" {
		from := max(0, to-r.window())
		b, err := r.read(from, to)
		if err != nil {
			return err
		}
		if open || long {
			nl := bytes.LastIndexByte(b, '\n')
			if nl < 0 {
				to, m.stopped = from, r.stop()
				continue
			}
			if open {
				m.end = from + int64(nl) + 1
			} else {
				m.broken++
			}
			open, long = false, false
			b, to = b[:nl+1], from+int64(nl)+1
		}
		if from > 0 {
			first := bytes.IndexByte(b, '\n')
			if first == len(b)-1 {
				if to-from == r.window() {
					long, to = true, from
				}
				m.stopped = r.stop()
				continue
			}
			b, from = b[first+1:], from+int64(first)+1
		}
		if lines > 0 {
			if more := int64(bytes.Count(b, []byte{'\n'})) - (lines - m.lines - m.broken); more >= 0 {
				for ; more > 0; more-- {
					cut := bytes.IndexByte(b, '\n') + 1
					b, from = b[cut:], from+int64(cut)
				}
				m.tally.readOlder(b)
				m.start = from
				return nil
			}
		}
		m.tally.readOlder(b)
		to = from
		if to > 0 {
			m.stopped = r.stop()
		}
	}
	if long {
		m.broken++
	}
	if open && m.stopped != "" {
		m.end, m.skipping = size, true
	}
	m.start = min(to, m.end)
	return nil
}

func (m *memory) forward(r *run, size int64) error {
	for first := true; m.end < size; first = false {
		if !first && r.stop() != "" {
			return nil
		}
		to := min(size, m.end+r.window())
		b, err := r.read(m.end, to)
		if err != nil {
			return err
		}
		if m.skipping {
			nl := bytes.IndexByte(b, '\n')
			if nl < 0 {
				m.end = to
				continue
			}
			m.end += int64(nl) + 1
			m.skipping = false
			m.broken++
			continue
		}
		nl := bytes.LastIndexByte(b, '\n')
		if nl < 0 {
			if int64(len(b)) < r.window() {
				return nil
			}
			m.end, m.skipping = to, true
			continue
		}
		m.tally.read(b[:nl+1])
		m.end += int64(nl) + 1
	}
	return nil
}

type Lines struct{ m *memory }

func NewLines() *Lines { return &Lines{&memory{tally: newTally()}} }

func (l *Lines) Add(line []byte) {
	l.m.line(line)
	l.m.end += int64(len(line)) + 1
}

func (l *Lines) Report() *Report {
	rep := l.m.report(l.m.end)
	rep.Source, rep.Whole = "lines", false
	return rep
}

func AskedLines(raw string, most int64) (int64, bool) {
	n, err := settings.PyIntCall(raw)
	if err != nil || settings.IntCmp(n, 1) < 0 {
		return 0, false
	}
	if settings.IntCmp(n, most) < 0 {
		return n.(int64), true
	}
	return most, true
}
