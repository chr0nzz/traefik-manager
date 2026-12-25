package dashboard

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type fakeNet struct {
	mu    sync.Mutex
	reply func(url string) (*reach.Response, error)
	sent  []*reach.Request
	delay time.Duration
}

func (f *fakeNet) Get(ctx context.Context, target string) (*reach.Response, error) {
	return nil, errors.New("not used")
}

func (f *fakeNet) Send(ctx context.Context, r *reach.Request) (*reach.Response, error) {
	f.mu.Lock()
	f.sent = append(f.sent, r)
	f.mu.Unlock()
	time.Sleep(f.delay)
	return f.reply(r.URL)
}

func (f *fakeNet) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

func jsonAnswer(status int, body string) *reach.Response {
	return &reach.Response{Status: status, Body: []byte(body), Header: http.Header{"Content-Type": {"application/json"}}}
}

func always(status int, body string) func(string) (*reach.Response, error) {
	return func(string) (*reach.Response, error) { return jsonAnswer(status, body), nil }
}

func releases(f *fakeNet) (*Releases, *time.Time) {
	now := time.Unix(1766100000, 0)
	return &Releases{Reach: &reach.Client{Getter: f}, Now: func() time.Time { return now }}, &now
}

const goodRelease = `{"tag_name": "v1.18.0", "html_url": "https://github.com/chr0nzz/traefik-manager/releases/tag/v1.18.0", "body": "notes"}`

func TestReleaseCacheTimes(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply func(string) (*reach.Response, error)
		ttl   time.Duration
	}{
		{"found", always(200, goodRelease), time.Hour},
		{"limited 403", always(403, ""), time.Hour},
		{"limited 429", always(429, ""), time.Hour},
		{"server error", always(500, ""), 5 * time.Minute},
		{"broken answer", always(200, "{"), 5 * time.Minute},
		{"list answer", always(200, "[1]"), 5 * time.Minute},
		{"refused", func(string) (*reach.Response, error) { return nil, syscall.ECONNREFUSED }, 5 * time.Minute},
	} {
		f := &fakeNet{reply: c.reply}
		r, now := releases(f)
		r.Info(ManagerRepo)
		*now = now.Add(c.ttl - time.Second)
		r.Info(ManagerRepo)
		if f.count() != 1 {
			t.Errorf("%s: asked %d times inside %s", c.name, f.count(), c.ttl)
		}
		*now = now.Add(time.Second)
		if r.Info(ManagerRepo); f.count() != 2 {
			t.Errorf("%s: asked %d times after %s", c.name, f.count(), c.ttl)
		}
		if r.Info(TraefikRepo); f.count() != 3 {
			t.Errorf("%s: repositories share one entry", c.name)
		}
	}
}

func TestTheLastGoodReleaseIsKept(t *testing.T) {
	f := &fakeNet{reply: always(200, goodRelease)}
	r, now := releases(f)
	first := r.Info(ManagerRepo)
	if first.Tag != "1.18.0" || first.Notes != "notes" || first.ErrorText(i18n.Null) != "" {
		t.Fatalf("%+v", first)
	}
	*now = now.Add(2 * time.Hour)
	f.reply = func(string) (*reach.Response, error) { return nil, syscall.ECONNREFUSED }
	got := r.Info(ManagerRepo)
	if got.Tag != "1.18.0" || got.URL != first.URL || got.Notes != "notes" || !strings.HasPrefix(got.ErrorText(i18n.Null), "HTTPSConnectionPool(") {
		t.Fatalf("%+v", got)
	}
	*now = now.Add(2 * time.Hour)
	f.reply = always(429, "")
	if got = r.Info(ManagerRepo); got.Tag != "1.18.0" || got.ErrorText(i18n.Null) != "rate limited by GitHub, retrying later" {
		t.Fatalf("%+v", got)
	}
	*now = now.Add(2 * time.Hour)
	f.reply = always(200, "{}")
	if got = r.Info(ManagerRepo); got.Tag != "1.18.0" || got.ErrorText(i18n.Null) != "" {
		t.Fatalf("%+v", got)
	}
}

func TestReleaseRequest(t *testing.T) {
	f := &fakeNet{reply: always(200, goodRelease)}
	r, _ := releases(f)
	r.Info(ManagerRepo)
	q := f.sent[0]
	if q.URL != "https://api.github.com/repos/chr0nzz/traefik-manager/releases/latest" || q.Timeout != 10*time.Second ||
		q.Header["Accept"] != "application/vnd.github.v3+json" || q.Auth || q.Insecure || q.Open {
		t.Fatalf("%+v", q)
	}
}

func TestOnlyGitHubLinksAreKept(t *testing.T) {
	for link, want := range map[string]string{
		"https://github.com/a/b/releases/tag/v1": "https://github.com/a/b/releases/tag/v1", "http://github.com/a": "",
		"https://github.com.evil.test/a": "", "javascript:alert(1)": "", "https://evil.test/https://github.com/": "", "https://github.com@evil.test/": "",
	} {
		r, _ := releases(&fakeNet{reply: always(200, `{"tag_name": "v1", "html_url": "`+link+`"}`)})
		if got := r.Info(ManagerRepo); got.URL != want || got.Tag != "1" {
			t.Errorf("%s: %+v", link, got)
		}
	}
}

func TestReleaseRedirects(t *testing.T) {
	hop := func(to string) *reach.Response { return &reach.Response{Status: 301, Location: to} }
	for name, c := range map[string]struct {
		to    string
		tag   string
		calls int
	}{
		"moved repository": {"https://api.github.com/repositories/1/releases/latest", "1.18.0", 2},
		"relative":         {"/repositories/1/releases/latest", "1.18.0", 2},
		"other host":       {"https://evil.test/x", "", 1},
		"plain http":       {"http://api.github.com/repositories/1", "", 1},
		"look-alike host":  {"https://api.github.com.evil.test/", "", 1},
		"metadata address": {"http://169.254.169.254/latest", "", 1},
	} {
		f := &fakeNet{}
		f.reply = func(url string) (*reach.Response, error) {
			if strings.Contains(url, "/repos/") {
				return hop(c.to), nil
			}
			return jsonAnswer(200, goodRelease), nil
		}
		r, _ := releases(f)
		if got := r.Info(ManagerRepo); got.Tag != c.tag || f.count() != c.calls {
			t.Errorf("%s: %+v after %d requests", name, got, f.count())
		}
	}
	f := &fakeNet{reply: func(url string) (*reach.Response, error) { return hop(url), nil }}
	r, _ := releases(f)
	if got := r.Info(ManagerRepo); got.Tag != "" || got.Text == "" || f.count() != maxHops {
		t.Errorf("loop: %+v after %d requests", got, f.count())
	}
}

func TestLargeReleaseAnswersAreRefused(t *testing.T) {
	r, _ := releases(&fakeNet{reply: always(200, `{"tag_name": "v1", "body": "`+strings.Repeat("x", maxRelease)+`"}`)})
	if got := r.Info(ManagerRepo); got.Tag != "" || got.Notes != "" || got.ErrorText(i18n.Null) != tooLarge {
		t.Errorf("tag %q, %d characters of notes, %q", got.Tag, len(got.Notes), got.Text)
	}
	r, _ = releases(&fakeNet{reply: func(string) (*reach.Response, error) { return nil, reach.ErrTooLarge }})
	if got := r.Info(ManagerRepo); got.Text != tooLarge {
		t.Errorf("%+v", got)
	}
}

func TestParallelReadersAskOnce(t *testing.T) {
	f := &fakeNet{reply: always(200, goodRelease), delay: 20 * time.Millisecond}
	r, _ := releases(f)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if r.Info(ManagerRepo).Tag != "1.18.0" {
				t.Error("no tag")
			}
		})
	}
	wg.Wait()
	if f.count() != 1 {
		t.Errorf("asked %d times", f.count())
	}
}
