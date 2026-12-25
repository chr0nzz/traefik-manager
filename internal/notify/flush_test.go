package notify_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type hook struct {
	URL  string `json:"url"`
	Body any    `json:"body"`
}

type web struct {
	mu     sync.Mutex
	status int
	sent   []hook
	during func()
}

func (w *web) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	h := hook{URL: r.URL.String()}
	json.Unmarshal(b, &h.Body)
	w.mu.Lock()
	w.sent = append(w.sent, h)
	status, during := w.status, w.during
	w.mu.Unlock()
	if during != nil {
		during()
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
}

type box struct {
	*notify.Store
	t   *testing.T
	dir string
	now time.Time
	web *web
}

func toronto(t *testing.T) {
	loc, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Skip(err)
	}
	old := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = old })
}

func newBox(t *testing.T, cats *i18n.Catalogs, manager string) *box {
	b := &box{t: t, dir: t.TempDir(), now: time.Unix(1766100000, 0), web: &web{status: 200}}
	path := filepath.Join(b.dir, "manager.yml")
	os.WriteFile(path, []byte(manager), 0o600)
	b.Store = &notify.Store{Path: filepath.Join(b.dir, "notifications.yml"), Catalogs: cats, Now: func() time.Time { return b.now },
		Settings: &settings.Store{Path: path, Catalogs: cats, Env: func(string) (string, bool) { return "", false }},
		Sender:   &notify.Sender{Client: &http.Client{Transport: b.web}}, Async: func(f func()) { f() }}
	return b
}

func (b *box) queue() map[string]any {
	raw, _ := os.ReadFile(filepath.Join(b.dir, "notification_queue.json"))
	v := map[string]any{}
	json.Unmarshal(raw, &v)
	return v
}

func (b *box) items(id string) int {
	held, _ := b.queue()[id].(map[string]any)
	list, _ := held["items"].([]any)
	return len(list)
}

func plain(v any) any {
	raw, _ := json.Marshal(v)
	var out any
	json.Unmarshal(raw, &out)
	return out
}

func TestFlushMatchesV1(t *testing.T) {
	toronto(t)
	f, err := os.Open(filepath.Join("testdata", "flush.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Reports []struct {
			Name, Lang, Text string
			Items            json.RawMessage
			Dropped          int64
		}
		Flushes []struct {
			Name, Queue, Only, Lang string
			Channels                json.RawMessage
			Force                   bool
			Now                     float64
			Count                   int
			Sent                    []hook
			After                   map[string]any
		}
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	cats := i18n.Load(viewtest.LocaleDir(t))
	texts := map[string]bool{}
	for _, c := range v.Reports {
		raw, err := yamlrt.DecodeJSON(c.Items)
		if err != nil {
			t.Fatal(err)
		}
		var items []yamlrt.Map
		for _, it := range settings.FromJSON(raw).([]any) {
			items = append(items, it.(yamlrt.Map))
		}
		if got := notify.BuildReport(items, c.Dropped, cats.For(c.Lang)); got != c.Text {
			t.Errorf("report %s %s %d\n got %q\nwant %q", c.Name, c.Lang, c.Dropped, got, c.Text)
		}
		texts[c.Text] = true
	}
	if len(texts) < 100 || len(v.Flushes) < 150 {
		t.Fatalf("weak vectors: %d texts, %d flushes", len(texts), len(v.Flushes))
	}
	for _, c := range v.Flushes {
		b := newBox(t, cats, fmt.Sprintf("default_language: '%s'\nnotification_channels: %s\n", c.Lang, c.Channels))
		b.now = time.Unix(int64(c.Now), 0)
		os.WriteFile(filepath.Join(b.dir, "notification_queue.json"), []byte(c.Queue), 0o600)
		n := b.FlushQueue(context.Background(), c.Only, c.Force)
		if n != c.Count || !reflect.DeepEqual(plain(b.web.sent), plain(c.Sent)) && len(b.web.sent)+len(c.Sent) > 0 {
			t.Errorf("%s: %d sent\n got %v\nwant %d %v", c.Name, n, b.web.sent, c.Count, c.Sent)
		}
		if got := b.queue(); !reflect.DeepEqual(got, c.After) {
			t.Errorf("%s: queue\n got %v\nwant %v", c.Name, got, c.After)
		}
	}
}

const digest = "notification_channels:\n- {id: c1, kind: generic, name: hook, url: 'https://hook.test/x', digest: hourly}\n"

func TestAReportThatCannotBeDeliveredIsTriedAgainUntilItIsTooOld(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	b.Add("error", notify.Plain("first"), "config", true)
	b.now = b.now.Add(3 * time.Hour)
	b.Add("info", notify.Plain("second"), "config", true)
	b.web.status = 500
	for i := 1; i <= 3; i++ {
		if n := b.FlushQueue(context.Background(), "", false); n != 0 || len(b.web.sent) != i || b.items("c1") != 2 {
			t.Fatalf("run %d: %d delivered, %d requests, %d kept", i, n, len(b.web.sent), b.items("c1"))
		}
		b.now = b.now.Add(notify.FlushInterval)
	}
	b.now = b.now.Add(21 * time.Hour)
	b.FlushQueue(context.Background(), "", false)
	if last := fmt.Sprint(b.web.sent[3].Body); b.items("c1") != 1 || strings.Contains(last, "first") || !strings.Contains(last, "second") {
		t.Fatalf("%d kept, sent %s", b.items("c1"), last)
	}
	b.web.status = 200
	if n := b.FlushQueue(context.Background(), "", false); n != 1 || len(b.queue()) != 0 {
		t.Fatalf("%d delivered, queue %v", n, b.queue())
	}
	b.Add("info", notify.Plain("third"), "config", true)
	b.web.status = 500
	b.now = b.now.Add(25 * time.Hour)
	before := len(b.web.sent)
	if b.FlushQueue(context.Background(), "", false); len(b.web.sent) != before || len(b.queue()) != 0 {
		t.Fatalf("an old report was sent or kept: %v", b.queue())
	}
}

func TestAChannelWithoutItsAddressKeepsTheReport(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), strings.Replace(digest, "https://hook.test/x", "", 1))
	b.Add("error", notify.Plain("first"), "config", true)
	b.now = b.now.Add(2 * time.Hour)
	if n := b.FlushQueue(context.Background(), "", false); n != 0 || b.items("c1") != 1 {
		t.Fatalf("%d delivered, %d kept", n, b.items("c1"))
	}
}

func TestTheLockIsFreeWhileAReportIsSent(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	b.Add("error", notify.Plain("first"), "config", true)
	b.now = b.now.Add(2 * time.Hour)
	b.web.during = func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			b.Add("warning", notify.Plain("while sending"), "config", true)
			if n := b.FlushQueue(context.Background(), "", true); n != 0 {
				t.Errorf("a second flush sent %d reports", n)
			}
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the store is locked while a channel answers")
		}
	}
	if n := b.FlushQueue(context.Background(), "", false); n != 1 {
		t.Fatalf("%d", n)
	}
	b.web.during = nil
	if len(b.web.sent) != 1 || b.items("c1") != 1 || strings.Contains(fmt.Sprint(b.queue()), "first") {
		t.Fatalf("%d requests, queue %v", len(b.web.sent), b.queue())
	}
	if n := b.FlushQueue(context.Background(), "", false); n != 0 {
		t.Fatal("the next digest did not wait for its own hour")
	}
	b.now = b.now.Add(time.Hour)
	if n := b.FlushQueue(context.Background(), "", false); n != 1 || len(b.queue()) != 0 {
		t.Fatalf("%d %v", n, b.queue())
	}
}

func TestUnreadableSettingsKeepTheQueue(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	b.Add("error", notify.Plain("first"), "config", true)
	b.now = b.now.Add(2 * time.Hour)
	os.WriteFile(filepath.Join(b.dir, "manager.yml"), []byte("a: [\n"), 0o600)
	if n := b.FlushQueue(context.Background(), "", false); n != 0 || b.items("c1") != 1 {
		t.Fatalf("%d delivered, %d kept", n, b.items("c1"))
	}
}

func TestAStoppedFlushSendsNothingAndKeepsTheQueue(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	b.Add("error", notify.Plain("first"), "config", true)
	b.now = b.now.Add(2 * time.Hour)
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if n := b.FlushQueue(ctx, "", false); n != 0 || len(b.web.sent) != 0 || b.items("c1") != 1 {
		t.Fatalf("%d delivered, %d kept", n, b.items("c1"))
	}
}

func TestDroppedItemsAreCountedOnce(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	for i := 0; i < notify.QueueMax+3; i++ {
		b.Add("info", notify.Plain(fmt.Sprintf("m%d", i)), "config", true)
	}
	if b.items("c1") != notify.QueueMax {
		t.Fatalf("%d queued", b.items("c1"))
	}
	b.now = b.now.Add(2 * time.Hour)
	if b.FlushQueue(context.Background(), "", false) != 1 || !strings.Contains(fmt.Sprint(b.web.sent[0].Body), "and 3 more") {
		t.Fatalf("%v", b.web.sent)
	}
	if len(b.queue()) != 0 {
		t.Fatalf("%v", b.queue())
	}
}

func TestDroppedItemsAreNotCarriedIntoTheNextReport(t *testing.T) {
	b := newBox(t, i18n.Load(t.TempDir()), digest)
	b.Add("info", notify.Plain("first"), "config", true)
	path := filepath.Join(b.dir, "notification_queue.json")
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, []byte(strings.Replace(string(raw), `"dropped": 0`, `"dropped": 3`, 1)), 0o600)
	b.now = b.now.Add(2 * time.Hour)
	b.web.during = func() { b.Add("info", notify.Plain("second"), "config", true) }
	b.FlushQueue(context.Background(), "", false)
	b.web.during = nil
	b.now = b.now.Add(2 * time.Hour)
	b.FlushQueue(context.Background(), "", false)
	if len(b.web.sent) != 2 || !strings.Contains(fmt.Sprint(b.web.sent[0].Body), "and 3 more") || strings.Contains(fmt.Sprint(b.web.sent[1].Body), "more") {
		t.Fatalf("%v", b.web.sent)
	}
}
