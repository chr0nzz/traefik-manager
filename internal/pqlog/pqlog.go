package pqlog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	window     = 2 << 20
	mostBytes  = 1 << 30
	mostTime   = 3 * time.Second
	printBytes = 512

	StoppedBySize = "size"
	StoppedByTime = "time"
)

var errChanged = errors.New("the access log changed while it was read")

type Counter struct {
	once sync.Once
	turn chan struct{}
	seen *memory

	window int64
	bytes  int64
	time   time.Duration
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
	c.turn, c.window, c.bytes, c.time = make(chan struct{}, 1), window, mostBytes, mostTime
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
	return rep.Judge(version).Body()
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
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for try := 0; ; try++ {
		rep, err := c.count(path, lines)
		if !errors.Is(err, errChanged) || try == 2 {
			return rep, err
		}
	}
}

func (c *Counter) count(path string, lines int64) (*Report, error) {
	f, st, err := fileio.OpenRegular(path)
	if err != nil {
		if !errors.Is(err, fs.ErrPermission) {
			c.seen = nil
		}
		return nil, err
	}
	defer f.Close()
	r := &run{f: f, buf: make([]byte, min(c.window, max(st.Size(), printBytes))), left: c.bytes, until: time.Now().Add(c.time)}
	if lines > 0 {
		m := &memory{file: st, tally: newTally()}
		if err := m.back(r, st.Size(), lines); err != nil {
			return nil, err
		}
		return m.report(st.Size()), nil
	}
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
				m.tally.read(b)
				m.start = from
				return nil
			}
		}
		m.tally.read(b)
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

func OfLines(lines []string) *Report {
	m := &memory{tally: newTally()}
	for _, l := range lines {
		m.line([]byte(l))
		m.end += int64(len(l)) + 1
	}
	rep := m.report(m.end)
	rep.Source, rep.Whole = "lines", false
	return rep
}
