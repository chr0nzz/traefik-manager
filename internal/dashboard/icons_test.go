package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const png = pngSignature + "body"

func iconAnswer(status int, ctype, body string) func(string) (*reach.Response, error) {
	return func(string) (*reach.Response, error) {
		return &reach.Response{Status: status, Body: []byte(body), Header: http.Header{"Content-Type": {ctype}}}, nil
	}
}

func icons(t *testing.T, f *fakeNet) *Icons {
	return &Icons{Dir: filepath.Join(t.TempDir(), "cache"), Reach: &reach.Client{Getter: f}}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestIconIsFetchedOnceAndStored(t *testing.T) {
	f := &fakeNet{reply: iconAnswer(200, "image/png", png)}
	c := icons(t, f)
	for range 3 {
		got, ok := c.Get(context.Background(), "plex")
		if !ok || string(got.Body) != png || got.Type != "image/png" || got.Path != filepath.Join(c.Dir, "plex.png") {
			t.Fatalf("%+v %v", got, ok)
		}
	}
	if f.count() != 1 || f.sent[0].URL != "https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/plex.png" || f.sent[0].Timeout != 2*time.Second || f.sent[0].Open {
		t.Fatalf("%d requests, %+v", f.count(), f.sent[0])
	}
	entries, _ := os.ReadDir(c.Dir)
	if len(entries) != 1 {
		t.Errorf("files %v", entries)
	}
}

func TestOnlyARealMissIsRemembered(t *testing.T) {
	for name, c := range map[string]struct {
		reply func(string) (*reach.Response, error)
		kept  bool
	}{
		"404":          {iconAnswer(404, "text/plain", ""), true},
		"403":          {iconAnswer(403, "", ""), false},
		"500":          {iconAnswer(500, "", ""), false},
		"302":          {iconAnswer(302, "", ""), false},
		"wrong type":   {iconAnswer(200, "text/html", png), false},
		"not a PNG":    {iconAnswer(200, "image/png", "<svg onload=alert(1)>"), false},
		"too large":    {iconAnswer(200, "image/png", pngSignature+strings.Repeat("x", maxNewIcon)), false},
		"unreachable":  {func(string) (*reach.Response, error) { return nil, context.DeadlineExceeded }, false},
		"size reached": {func(string) (*reach.Response, error) { return nil, reach.ErrTooLarge }, false},
	} {
		f := &fakeNet{reply: c.reply}
		i := icons(t, f)
		if _, ok := i.Get(context.Background(), "plex"); ok {
			t.Errorf("%s: icon found", name)
		}
		if exists(filepath.Join(i.Dir, "plex.404")) != c.kept || exists(filepath.Join(i.Dir, "plex.png")) {
			t.Errorf("%s: miss kept %v", name, !c.kept)
		}
		i.Get(context.Background(), "plex")
		if want := map[bool]int{true: 1, false: 2}[c.kept || name == "unreachable"]; f.count() != want {
			t.Errorf("%s: %d requests, want %d", name, f.count(), want)
		}
	}
}

func TestMissesAreTriedAgainAfterSevenDays(t *testing.T) {
	f := &fakeNet{reply: iconAnswer(404, "", "")}
	c := icons(t, f)
	os.MkdirAll(c.Dir, 0o755)
	miss := filepath.Join(c.Dir, "plex.404")
	set := func(age time.Duration) {
		os.WriteFile(miss, nil, 0o644)
		at := time.Now().Add(-age)
		os.Chtimes(miss, at, at)
	}
	set(7*24*time.Hour - time.Minute)
	if c.Get(context.Background(), "plex"); f.count() != 0 {
		t.Fatal("asked before seven days")
	}
	set(7*24*time.Hour + time.Minute)
	if c.Get(context.Background(), "plex"); f.count() != 1 {
		t.Fatal("not asked after seven days")
	}
	if c.Get(context.Background(), "plex"); f.count() != 1 {
		t.Fatal("the new miss kept the old date")
	}
	set(-48 * time.Hour)
	if c.Get(context.Background(), "plex"); f.count() != 2 {
		t.Fatal("a date in the future hides the icon")
	}
	set(8 * 24 * time.Hour)
	f.reply = iconAnswer(200, "image/png", png)
	if _, ok := c.Get(context.Background(), "plex"); !ok || exists(miss) {
		t.Fatal("found icon keeps its miss file")
	}
}

func TestLinksInTheCacheAreNotFollowed(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o022))
	f := &fakeNet{reply: iconAnswer(404, "", "")}
	c := icons(t, f)
	os.MkdirAll(c.Dir, 0o755)
	secret := filepath.Join(filepath.Dir(c.Dir), "secret")
	os.WriteFile(secret, []byte(png+"secret"), 0o600)
	os.Symlink(secret, filepath.Join(c.Dir, "plex.png"))
	if got, ok := c.Get(context.Background(), "plex"); ok {
		t.Fatalf("read through a link: %q", got.Body)
	}
	f.reply = iconAnswer(200, "image/png", png)
	os.Remove(filepath.Join(c.Dir, "plex.404"))
	if got, ok := c.Get(context.Background(), "plex"); !ok || string(got.Body) != png {
		t.Fatalf("%v %q", ok, got.Body)
	}
	if b, _ := os.ReadFile(secret); string(b) != png+"secret" {
		t.Fatalf("wrote through a link: %q", b)
	}
	if st, err := os.Lstat(filepath.Join(c.Dir, "plex.png")); err != nil || st.Mode() != 0o644 {
		t.Fatalf("mode taken from the link target: %v %v", st, err)
	}
}

func TestDamagedIconsAreFetchedAgain(t *testing.T) {
	f := &fakeNet{reply: iconAnswer(200, "image/png", png)}
	c := icons(t, f)
	os.MkdirAll(c.Dir, 0o755)
	file := filepath.Join(c.Dir, "plex.png")
	os.WriteFile(file, nil, 0o644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(file, old, old)
	if got, ok := c.Get(context.Background(), "plex"); !ok || string(got.Body) != png || time.Since(got.ModTime) > time.Minute {
		t.Fatalf("%v %q %v", ok, got.Body, got.ModTime)
	}
	mask := syscall.Umask(0o077)
	defer syscall.Umask(mask)
	c.Get(context.Background(), "other")
	if st, err := os.Stat(filepath.Join(c.Dir, "other.png")); err != nil || st.Mode() != 0o600 {
		t.Fatalf("umask ignored: %v %v", st, err)
	}
}

func TestCacheHasAFileLimit(t *testing.T) {
	f := &fakeNet{reply: iconAnswer(404, "", "")}
	c := icons(t, f)
	os.MkdirAll(c.Dir, 0o755)
	old := time.Now().Add(-30 * 24 * time.Hour)
	for i := range maxMisses {
		p := filepath.Join(c.Dir, fmt.Sprintf("m%d.404", i))
		os.WriteFile(p, nil, 0o644)
		if i < 3 {
			os.Chtimes(p, old, old)
		}
	}
	for _, slug := range []string{"a", "b", "c", "d", "e"} {
		c.Get(context.Background(), slug)
	}
	entries, _ := os.ReadDir(c.Dir)
	if len(entries) != maxMisses || !exists(filepath.Join(c.Dir, "c.404")) || exists(filepath.Join(c.Dir, "d.404")) || exists(filepath.Join(c.Dir, "m0.404")) {
		t.Fatalf("%d files", len(entries))
	}
	for i := range maxIcons {
		os.WriteFile(filepath.Join(c.Dir, fmt.Sprintf("i%d.png", i)), []byte(png), 0o644)
	}
	f.reply = iconAnswer(200, "image/png", png)
	if got, ok := c.Get(context.Background(), "new"); !ok || string(got.Body) != png || got.ModTime.IsZero() {
		t.Fatalf("%v %+v", ok, got)
	}
	if exists(filepath.Join(c.Dir, "new.png")) {
		t.Fatal("stored over the limit")
	}
}

func TestIconNames(t *testing.T) {
	f := &fakeNet{reply: iconAnswer(200, "image/png", png)}
	c := icons(t, f)
	for _, slug := range []string{"", "../x", "a/b", "A", "a.b", strings.Repeat("a", maxSlug+1), "a\x00"} {
		if _, ok := c.Get(context.Background(), slug); ok || f.count() != 0 {
			t.Errorf("%q accepted", slug)
		}
	}
	if got := Slug("../../Mana_ger.PNG%"); got != "managerpng" {
		t.Errorf("slug %q", got)
	}
}

func TestIconFetchesAreLimited(t *testing.T) {
	var running, most atomic.Int32
	f := &fakeNet{reply: func(string) (*reach.Response, error) {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		running.Add(-1)
		return nil, reach.ErrTooLarge
	}}
	c := icons(t, f)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() { c.Get(context.Background(), fmt.Sprintf("i%d", i)) })
	}
	wg.Wait()
	if m := most.Load(); m != iconFetches || f.count() != 40 {
		t.Errorf("%d at once, %d requests", m, f.count())
	}
	f.reply = func(string) (*reach.Response, error) {
		time.Sleep(200 * time.Millisecond)
		return nil, reach.ErrTooLarge
	}
	for i := range iconFetches {
		go c.Get(context.Background(), fmt.Sprintf("j%d", i))
	}
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := f.count()
	if c.Get(ctx, "late"); f.count() != before {
		t.Error("a caller that left still asked")
	}
}

func TestASourceThatDoesNotAnswerIsLeftAloneForAMinute(t *testing.T) {
	now := time.Now()
	f := &fakeNet{reply: func(string) (*reach.Response, error) { return nil, context.DeadlineExceeded }}
	c := icons(t, f)
	c.Now = func() time.Time { return now }
	for _, slug := range []string{"plex", "grafana", "sonarr"} {
		c.Get(context.Background(), slug)
	}
	if f.count() != 1 {
		t.Fatalf("%d requests while the source does not answer", f.count())
	}
	now = now.Add(time.Minute)
	f.reply = iconAnswer(200, "image/png", png)
	if _, ok := c.Get(context.Background(), "plex"); !ok {
		t.Fatal("not asked again after a minute")
	}
	now = now.Add(-time.Hour)
	if _, ok := c.Get(context.Background(), "grafana"); !ok {
		t.Fatal("a clock that went back keeps the pause")
	}
}

func TestACallerWhoLeavesDoesNotStopTheIcons(t *testing.T) {
	ctx, leave := context.WithCancel(context.Background())
	f := &fakeNet{reply: func(string) (*reach.Response, error) { leave(); return nil, context.Canceled }}
	c := icons(t, f)
	c.Get(ctx, "plex")
	f.reply = iconAnswer(200, "image/png", png)
	if _, ok := c.Get(context.Background(), "plex"); !ok {
		t.Fatal("one cancelled request stops all icons")
	}
}
