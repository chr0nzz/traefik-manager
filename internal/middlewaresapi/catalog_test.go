package middlewaresapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type script struct {
	mu     sync.Mutex
	answer func(url string) (*reach.Response, error)
	urls   []string
	wait   time.Duration
}

func (s *script) Get(ctx context.Context, url string) (*reach.Response, error) {
	return nil, errors.New("not used")
}

func (s *script) Send(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	s.mu.Lock()
	s.urls = append(s.urls, r.URL)
	s.mu.Unlock()
	if r.Timeout != 8*time.Second || r.Open || r.Insecure || r.Auth || len(r.Header) != 0 {
		return nil, errors.New("wrong request")
	}
	time.Sleep(s.wait)
	return s.answer(r.URL)
}

func answer(status int, body, location string) func(string) (*reach.Response, error) {
	return func(url string) (*reach.Response, error) {
		h := http.Header{"Content-Type": {"application/json"}}
		return &reach.Response{Status: status, Body: []byte(body), Location: location, URL: url, Header: h}, nil
	}
}

const oneItem = `[{"import": "github.com/a/b", "latestVersion": "v1"}]`

func newCatalog() (*Catalog, *script, *time.Time) {
	s := &script{answer: answer(200, oneItem, "")}
	at := time.Unix(1766000000, 0)
	return &Catalog{Reach: &reach.Client{Getter: s}, Now: func() time.Time { return at }}, s, &at
}

func TestCatalogIsKeptForADayAndAskedAgainAfterAFailure(t *testing.T) {
	c, s, at := newCatalog()
	start := *at
	for _, step := range []struct {
		after  time.Duration
		answer func(string) (*reach.Response, error)
		asked  int
		want   string
	}{
		{0, answer(500, "", ""), 1, ""},
		{15 * time.Minute, answer(200, oneItem, ""), 1, ""},
		{15*time.Minute + time.Second, answer(200, oneItem, ""), 2, "v1"},
		{24 * time.Hour, answer(500, "", ""), 2, "v1"},
		{24*time.Hour + 15*time.Minute + time.Second, answer(500, "", ""), 2, "v1"},
		{24*time.Hour + 15*time.Minute + 2*time.Second, answer(500, "", ""), 3, "v1"},
		{24*time.Hour + 30*time.Minute, answer(200, `[{"import": "github.com/a/b", "latestVersion": "v2"}]`, ""), 3, "v1"},
		{24*time.Hour + 31*time.Minute, answer(200, `[{"import": "github.com/a/b", "latestVersion": "v2"}]`, ""), 4, "v2"},
	} {
		*at = start.Add(step.after)
		s.answer = step.answer
		got, _ := c.Versions()["github.com/a/b"].(string)
		if got != step.want || len(s.urls) != step.asked {
			t.Errorf("after %s: %q with %d requests, want %q with %d", step.after, got, len(s.urls), step.want, step.asked)
		}
	}
}

func TestCatalogRedirectsStayOnTheHost(t *testing.T) {
	for _, to := range []string{"https://evil.test/x", "http://plugins.traefik.io/x", "//evil.test/x", "https://plugins.traefik.io.evil.test/x", "https://plugins.traefik.io@evil.test/x", "https://plugins.traefik.io:8443/x", "http://169.254.169.254/"} {
		c, s, _ := newCatalog()
		s.answer = answer(302, "", to)
		if got := c.Versions(); len(got) != 0 || len(s.urls) != 1 {
			t.Errorf("%s: %v, asked %v", to, got, s.urls)
		}
	}
	c, s, _ := newCatalog()
	s.answer = answer(302, "", "/again")
	if got := c.Versions(); len(got) != 0 || len(s.urls) != 5 {
		t.Errorf("loop: %v, %d requests", got, len(s.urls))
	}
}

func TestCatalogSizeAndErrors(t *testing.T) {
	c, s, _ := newCatalog()
	s.answer = func(string) (*reach.Response, error) { return nil, reach.ErrTooLarge }
	if got := c.Versions(); got == nil || len(got) != 0 {
		t.Errorf("too large: %v", got)
	}
	for _, body := range []string{`[{"import": NaN}]`, "[" + strings.Repeat("[", 5000) + strings.Repeat("]", 5000) + "]", "\xff\xfe"} {
		c, s, _ := newCatalog()
		s.answer = answer(200, body, "")
		if got := c.Versions(); len(got) != 0 || len(s.urls) != 1 {
			t.Errorf("%.20q: %v", body, got)
		}
	}
}

func TestAFailedCatalogAnswerIsNotRead(t *testing.T) {
	for _, status := range []int{400, 403, 404, 429, 500, 503} {
		c, s, _ := newCatalog()
		s.answer = answer(status, oneItem, "")
		if got := c.Versions(); len(got) != 0 {
			t.Errorf("%d: %v", status, got)
		}
	}
}

func TestParallelReadersSendOneRequest(t *testing.T) {
	c, s, _ := newCatalog()
	s.wait = 20 * time.Millisecond
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if c.Versions()["github.com/a/b"] == "v1" {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 30 || len(s.urls) != 1 {
		t.Errorf("%d readers served with %d requests", ok.Load(), len(s.urls))
	}
}
