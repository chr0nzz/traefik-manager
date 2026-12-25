package geoip

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	address         = "https://download.db-ip.com/free/dbip-country-lite-%s.mmdb.gz"
	downloadTimeout = 90 * time.Second
	downloadTotal   = 15 * time.Minute
)

var (
	maxDownload int64 = 128 << 20
	maxUnpacked int64 = MaxUnpacked
	knownIPs          = []string{"8.8.8.8", "1.1.1.1", "9.9.9.9", "2001:4860:4860::8888"}
	tmpSeq      atomic.Uint64
)

type Updater struct {
	Reach *reach.Client
	Path  func() (string, bool)
	Now   func() time.Time

	mu      sync.Mutex
	running *update
}

type update struct {
	done  chan struct{}
	path  string
	month string
	ok    bool
	asked bool
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.n += int64(n); c.n > maxDownload {
		return 0, fmt.Errorf("download passed %d bytes", maxDownload)
	}
	return n, err
}

func unpack(body io.Reader, out io.Writer) (int64, error) {
	in := &counter{r: body}
	zr, err := gzip.NewReader(in)
	if err != nil {
		if err == io.EOF {
			return 0, nil
		}
		return 0, err
	}
	zr.Multistream(false)
	n, err := io.Copy(out, io.LimitReader(zr, maxUnpacked+1))
	if err != nil {
		return n, err
	}
	if n > maxUnpacked {
		return n, fmt.Errorf("unpacked past %d bytes", maxUnpacked)
	}
	_, err = io.Copy(io.Discard, in)
	return n, err
}

func usable(path string) bool {
	r, _, err := load(path)
	if err != nil {
		return false
	}
	for _, ip := range knownIPs {
		if Lookup(r, ip) != nil {
			return true
		}
	}
	return false
}

func text(err error) string {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Err.Error()
	}
	var l *os.LinkError
	if errors.As(err, &l) {
		return l.Err.Error()
	}
	return reach.FailureText(err, "", i18n.Null)
}

func (u *Updater) store(run *update, month string, body io.Reader) error {
	path, ok := u.Path()
	if !ok || path == "" {
		return errors.New("the database path could not be checked")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp.%d.%d", path, os.Getpid(), tmpSeq.Add(1))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	n, err := unpack(body, f)
	if err == nil {
		err = f.Sync()
	}
	if closed := f.Close(); err == nil {
		err = closed
	}
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, gzip.ErrHeader), errors.Is(err, gzip.ErrChecksum):
		return fmt.Errorf("%s: incomplete or damaged download", month)
	case err != nil:
		return err
	case n == 0:
		return fmt.Errorf("%s: no data", month)
	case !usable(tmp):
		return fmt.Errorf("%s: not a GeoIP database", month)
	}
	run.path = path
	return os.Rename(tmp, path)
}

func months(now time.Time) []string {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return []string{first.Format("2006-01"), first.AddDate(0, -1, 0).Format("2006-01")}
}

func (u *Updater) begin(asked bool) (run *update, mine bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.running != nil {
		u.running.asked = u.running.asked || asked
		return u.running, false
	}
	u.running = &update{done: make(chan struct{}), asked: asked}
	return u.running, true
}

func (u *Updater) end(run *update, month string, ok bool) (asked bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	run.month, run.ok = month, ok
	u.running = nil
	close(run.done)
	return run.asked
}

func (u *Updater) Update(ctx context.Context, info *log.Logger) (string, bool) {
	for {
		run, mine := u.begin(true)
		if mine {
			month, ok := u.guarded(context.WithoutCancel(ctx), run, info)
			u.end(run, month, ok)
			return month, ok
		}
		select {
		case <-run.done:
		case <-ctx.Done():
			return "unknown error", false
		}
		if path, _ := u.Path(); run.ok && run.month != "" && path == run.path {
			return run.month, true
		}
	}
}

func (u *Updater) Refresh(ctx context.Context, info *log.Logger, stale func() bool) (month string, ok, told bool) {
	run, mine := u.begin(false)
	if !mine {
		select {
		case <-run.done:
			return run.month, run.ok, run.ok
		case <-ctx.Done():
			return "", false, true
		}
	}
	if !stale() {
		u.end(run, "", true)
		return "", true, true
	}
	month, ok = u.guarded(ctx, run, info)
	return month, ok, u.end(run, month, ok) && ok
}

func (u *Updater) guarded(ctx context.Context, run *update, info *log.Logger) (month string, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			u.end(run, "unknown error", false)
			panic(p)
		}
	}()
	return u.download(ctx, run, info)
}

func (u *Updater) download(ctx context.Context, run *update, info *log.Logger) (string, bool) {
	now := time.Now()
	if u.Now != nil {
		now = u.Now()
	}
	last := "unknown error"
	for _, month := range months(now) {
		done := false
		err := u.Reach.Stream(ctx, &reach.Request{Method: "GET", URL: fmt.Sprintf(address, month),
			Connect: downloadTimeout, Timeout: downloadTimeout, Total: downloadTotal}, func(resp *reach.Response, body io.Reader) error {
			if resp.Status != 200 {
				return fmt.Errorf("HTTP %d", resp.Status)
			}
			if err := u.store(run, month, body); err != nil {
				return err
			}
			done = true
			return nil
		})
		if done {
			if info != nil {
				info.Printf("GeoIP database updated (DB-IP %s)", month)
			}
			return month, true
		}
		if err != nil {
			last = text(err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return last, false
}
