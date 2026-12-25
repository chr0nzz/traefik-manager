package notify

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version/versiontest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type sent struct {
	URL     string            `json:"url"`
	Body    string            `json:"body"`
	CType   string            `json:"ctype"`
	Auth    string            `json:"auth"`
	Headers map[string]string `json:"headers"`
	UA      string            `json:"ua"`
}

type goldenFile struct {
	Channels []json.RawMessage `json:"channels"`
	Sends    []struct {
		Channel int    `json:"channel"`
		Type    string `json:"type"`
		Title   string `json:"title"`
		Reply   string `json:"reply"`
		OK      bool   `json:"ok"`
		Err     string `json:"err"`
		Sent    []sent `json:"sent"`
	} `json:"sends"`
	Steps []struct {
		Name   string          `json:"name"`
		Result json.RawMessage `json:"result"`
		State  struct {
			Data    string `json:"data"`
			Counter string `json:"counter"`
			Queue   string `json:"queue"`
		} `json:"state"`
		Now float64 `json:"now"`
	} `json:"steps"`
	Quiet []struct {
		Window string  `json:"window"`
		At     float64 `json:"at"`
		Quiet  bool    `json:"quiet"`
	} `json:"quiet"`
}

func loadGolden(t *testing.T) goldenFile {
	f, err := os.Open(filepath.Join("testdata", "golden.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, _ := gzip.NewReader(f)
	raw, _ := io.ReadAll(zr)
	var g goldenFile
	if err := json.Unmarshal(versiontest.Ours(raw), &g); err != nil {
		t.Fatal(err)
	}
	return g
}

type capture struct {
	sent  []sent
	reply string
}

func (c *capture) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	h := map[string]string{}
	for k, v := range r.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-") || lk == "access-token" {
			h[k] = v[0]
		}
	}
	c.sent = append(c.sent, sent{URL: r.URL.String(), Body: string(b), CType: r.Header.Get("Content-Type"),
		Auth: r.Header.Get("Authorization"), Headers: h, UA: r.Header.Get("User-Agent")})
	resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}
	switch c.reply {
	case "fail":
		resp.StatusCode = 500
		resp.Body = io.NopCloser(strings.NewReader("  server   error\nwith https://discord.example/api/webhooks/123456789/secret-token-abcdef inside  "))
	case "pushover-errors":
		resp.StatusCode = 400
		resp.Body = io.NopCloser(strings.NewReader(`{"errors": ["user identifier is invalid", "", 5]}`))
	case "limit":
		resp.Body = io.NopCloser(strings.NewReader("{}"))
		resp.Header.Set("X-Limit-App-Remaining", " 9999 ")
	case "timeout":
		return nil, timeoutErr{}
	}
	return resp, nil
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "slow" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func toMap(t *testing.T, raw json.RawMessage) yamlrt.Map {
	v, err := yamlrt.DecodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return settings.FromJSON(v).(yamlrt.Map)
}

func TestProvidersMatchV1(t *testing.T) {
	g := loadGolden(t)
	cap := &capture{}
	s := &Sender{Client: &http.Client{Transport: cap, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, c := range g.Sends {
		cap.sent, cap.reply = nil, c.Reply
		ch := toMap(t, g.Channels[c.Channel])
		ok, errText := s.Send(ch, c.Type, c.Title, "Msg & <b>caf\u00e9</b> \U0001F600 \u00e9", "2026-12-19 10:00:00")
		id := settings.PyStr(field(ch, "kind", "")) + "/" + c.Type + "/" + c.Title + "/" + c.Reply
		want := c.Err
		if shortSecret(ch) && strings.HasPrefix(want, "HTTP ") {
			want, _, _ = strings.Cut(want, ":")
		}
		if ok != c.OK || errText != want {
			t.Errorf("%s: got %v %q want %v %q", id, ok, errText, c.OK, want)
		}
		if len(cap.sent) != len(c.Sent) {
			t.Errorf("%s: %d requests want %d", id, len(cap.sent), len(c.Sent))
			continue
		}
		for i := range c.Sent {
			want := c.Sent[i]
			if want.Headers == nil {
				want.Headers = map[string]string{}
			}
			if !reflect.DeepEqual(cap.sent[i], want) {
				t.Errorf("%s:\n got %+v\nwant %+v", id, cap.sent[i], want)
			}
		}
	}
}

func TestQuietHoursMatchV1(t *testing.T) {
	loc, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Skip(err)
	}
	old := time.Local
	time.Local = loc
	defer func() { time.Local = old }()
	for _, q := range loadGolden(t).Quiet {
		if got := InQuietHours(q.Window, time.Unix(int64(q.At), 0)); got != q.Quiet {
			t.Errorf("%q at %v: %v want %v", q.Window, q.At, got, q.Quiet)
		}
	}
}

func TestStoreMatchesV1(t *testing.T) {
	loc, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Skip(err)
	}
	old := time.Local
	time.Local = loc
	defer func() { time.Local = old }()
	g := loadGolden(t)
	dir := t.TempDir()
	now := 1766100000.0
	st := &Store{Path: filepath.Join(dir, "notifications.yml"), Now: func() time.Time {
		return time.Unix(0, int64(now*1e9))
	}, Async: func(func()) {}}
	os.WriteFile(st.Path, []byte("items:\n  - {ts: '2026-12-19 09:00:00', type: info, msg: old}\n  - {ts: bad, msg: x, id: 0}\n  - 5\n  - {id: 7, at: 3, msg: y}\n"), 0o644)
	run := map[string]func() any{
		"add-1":        func() any { return st.Add("info", Plain("First"), "config", true) },
		"dedupe":       func() any { return st.Add("info", Plain("First"), "config", true) },
		"other":        func() any { return st.Add("warning", Plain("  Second  "), "security", true) },
		"empty":        func() any { return st.Add("info", Plain("   "), "config", true) },
		"after-window": func() any { return st.Add("info", Plain("First"), "config", true) },
		"i18n": func() any {
			return st.Add("info", Translated(&i18n.Spec{ID: "Login from %(ip)s", Params: []i18n.Param{{Key: "ip", Value: "10.0.0.1"}}}), "security", true)
		},
		"delete":         func() any { return deleted(st.DeleteByID(7)) },
		"delete-missing": func() any { return deleted(st.DeleteByID(999)) },
		"bulk": func() any {
			for i := 0; i < 205; i++ {
				now += 10
				st.Add("info", Plain("bulk "+itoa(i)), "config", true)
			}
			return st.HighestID()
		},
		"queue":   func() any { st.queueAdd("ch1", "error", "Queued", "2026-12-19 11:00:00", "security"); return true },
		"queue-2": func() any { st.queueAdd("ch1", "info", "Queued 2", "2026-12-19 11:00:01", "config"); return true },
		"clear":   func() any { return st.Clear() == nil },
		"counter": func() any {
			os.WriteFile(st.Path+".next_id", []byte(" 41 \n"), 0o644)
			return st.Add("error", Plain("After counter"), "agent", true)
		},
	}
	for _, s := range g.Steps {
		if s.Name != "bulk" {
			now = s.Now
		}
		got := run[s.Name]()
		gotJSON, _ := json.Marshal(got)
		if string(gotJSON) != string(s.Result) {
			t.Errorf("%s: result %s want %s", s.Name, gotJSON, s.Result)
		}
		now = s.Now
		data, _ := os.ReadFile(st.Path)
		if !v1form.Same(string(data), s.State.Data) {
			t.Errorf("%s: data\n got %s\nwant %s", s.Name, clipStr(string(data)), clipStr(s.State.Data))
		}
		counter, _ := os.ReadFile(st.Path + ".next_id")
		if string(counter) != s.State.Counter {
			t.Errorf("%s: counter %q want %q", s.Name, counter, s.State.Counter)
		}
		queue, _ := os.ReadFile(filepath.Join(dir, "notification_queue.json"))
		if string(queue) != s.State.Queue {
			t.Errorf("%s: queue\n got %s\nwant %s", s.Name, queue, s.State.Queue)
		}
	}
}

func deleted(found bool, err error) bool { return found && err == nil }

func clipStr(s string) string {
	if len(s) > 600 {
		return s[:600] + "..."
	}
	return s
}

func itoa(i int) string { return settings.PyStr(int64(i)) }

func TestScrubAndMissing(t *testing.T) {
	ch := yamlrt.Map{{Key: "kind", Value: "gotify"}, {Key: "url", Value: "https://g"}, {Key: "token", Value: "short"}}
	if Scrub(ch, "short token") != "short token" {
		t.Fatal("a text without a long secret was changed")
	}
	ch = append(ch, yamlrt.Item{Key: "password", Value: "longpassword"})
	if Scrub(ch, "x longpassword y") != "x *** y" {
		t.Fatal("password not scrubbed")
	}
	if len(MissingFields(yamlrt.Map{{Key: "kind", Value: "telegram"}})) != 2 {
		t.Fatal("missing fields")
	}
	if !errors.Is(errTimeout, errTimeout) {
		t.Fatal()
	}
}
