package dashboard

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/sendfile"
)

const (
	iconTimeout  = 2 * time.Second
	iconURL      = "https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/"
	pngSignature = "\x89PNG\r\n\x1a\n"
	maxSlug      = 100
	maxNewIcon   = 1 << 20
	maxOldIcon   = 8 << 20
	maxIcons     = 5000
	maxMisses    = 2000
	missFor      = 7 * 24 * time.Hour
	clockSlack   = 24 * time.Hour
	iconFetches  = 8
	iconPause    = time.Minute
)

type Icons struct {
	Dir   string
	Reach *reach.Client
	Now   func() time.Time

	once  sync.Once
	slots chan struct{}
	store sync.Mutex
	asked sync.Mutex
	pause time.Time
}

func Slug(raw string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		return -1
	}, strings.ToLower(raw))
}

func (c *Icons) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func isPNG(b []byte) bool { return bytes.HasPrefix(b, []byte(pngSignature)) }

func (c *Icons) cached(path string) (sendfile.File, bool) {
	f, err := sendfile.Open(path, maxOldIcon, "image/png")
	return f, err == nil && isPNG(f.Body)
}

func (c *Icons) missFresh(st os.FileInfo) bool {
	age := c.now().Sub(st.ModTime())
	return age < missFor && age > -clockSlack
}

func (c *Icons) missing(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && c.missFresh(st)
}

func (c *Icons) Get(ctx context.Context, slug string) (sendfile.File, bool) {
	if slug == "" || len(slug) > maxSlug || Slug(slug) != slug {
		return sendfile.File{}, false
	}
	path := filepath.Join(c.Dir, slug+".png")
	if f, ok := c.cached(path); ok {
		return f, true
	}
	miss := filepath.Join(c.Dir, slug+".404")
	if c.missing(miss) {
		return sendfile.File{}, false
	}
	resp, ok := c.fetch(ctx, slug)
	if !ok {
		return sendfile.File{}, false
	}
	if resp.Status == http.StatusNotFound {
		c.save(miss, nil, maxMisses)
		return sendfile.File{}, false
	}
	if resp.Status != http.StatusOK || !strings.Contains(strings.Join(resp.Header.Values("Content-Type"), ", "), "image") ||
		len(resp.Body) > maxNewIcon || !isPNG(resp.Body) {
		return sendfile.File{}, false
	}
	full, err := c.save(path, resp.Body, maxIcons)
	if err != nil {
		return sendfile.File{}, false
	}
	if full {
		return sendfile.File{Path: path, Type: "image/png", Body: resp.Body, ModTime: c.now()}, true
	}
	os.Remove(miss)
	return c.cached(path)
}

func (c *Icons) fetch(ctx context.Context, slug string) (*reach.Response, bool) {
	c.once.Do(func() { c.slots = make(chan struct{}, iconFetches) })
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, false
	}
	if c.paused() {
		return nil, false
	}
	resp, err := c.Reach.Send(ctx, &reach.Request{Method: "GET", URL: iconURL + slug + ".png", Timeout: iconTimeout})
	if err != nil && ctx.Err() == nil && !errors.Is(err, reach.ErrTooLarge) {
		c.asked.Lock()
		c.pause = c.now().Add(iconPause)
		c.asked.Unlock()
	}
	return resp, err == nil
}

func (c *Icons) paused() bool {
	c.asked.Lock()
	defer c.asked.Unlock()
	left := c.pause.Sub(c.now())
	return left > 0 && left <= iconPause
}

func (c *Icons) save(path string, body []byte, limit int) (full bool, err error) {
	c.store.Lock()
	defer c.store.Unlock()
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return false, err
	}
	if c.count(filepath.Ext(path)) >= limit {
		return true, nil
	}
	if st, err := os.Lstat(path); err == nil && !st.IsDir() {
		os.Remove(path)
	}
	return false, fileio.WriteAtomic(path, body, fileio.Options{UmaskNew: true})
}

func (c *Icons) count(ext string) int {
	entries, err := os.ReadDir(c.Dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ext {
			continue
		}
		if ext == ".404" {
			if st, err := e.Info(); err == nil && st.Mode().IsRegular() && !c.missFresh(st) {
				os.Remove(filepath.Join(c.Dir, e.Name()))
				continue
			}
		}
		n++
	}
	return n
}
