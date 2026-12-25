package notify

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type echo struct {
	before string
	header bool
}

func (e echo) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	var b strings.Builder
	b.WriteString(e.before + string(body) + " " + r.URL.String() + " " + r.URL.RequestURI())
	for k, v := range r.Header {
		b.WriteString(" " + k + "=" + strings.Join(v, ","))
	}
	resp := &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(b.String()))}
	if e.header {
		resp.StatusCode = 200
		resp.Header.Set("X-Limit-App-Remaining", b.String())
	}
	return resp, nil
}

func channel(kv ...string) yamlrt.Map {
	c := yamlrt.Map{}
	for i := 0; i < len(kv); i += 2 {
		c = append(c, yamlrt.Item{Key: kv[i], Value: kv[i+1]})
	}
	return c
}

var secretChannels = []struct {
	c       yamlrt.Map
	secrets []string
}{
	{channel("kind", "discord", "url", "https://d.test/api/webhooks/123456789/HOOKSECRET"), []string{"HOOKSECRET", "123456789"}},
	{channel("kind", "slack", "url", "https://s.test/T0/SLACKSECRET", "username", "me", "password", "pass word+1"), []string{"SLACKSECRET", "pass word+1", "bWU6cGFzcyB3b3JkKzE="}},
	{channel("kind", "ntfy", "url", "https://n.test/topic-secret?auth=QUERY%2FSECRET"), []string{"topic-secret", "QUERY%2FSECRET", "QUERY/SECRET"}},
	{channel("kind", "generic", "url", "https://me:URLPASSWORD@g.test/h%C3%A9-secret"), []string{"URLPASSWORD", "h%C3%A9-secret", "hé-secret"}},
	{channel("kind", "unifiedpush", "url", "https://u.test/UPSECRET12?up=1"), []string{"UPSECRET12"}},
	{channel("kind", "gotify", "url", "https://me:URLPASSWORD@go.test/x?k=QUERYSECRET", "token", "GOTIFYTOKEN"), []string{"GOTIFYTOKEN", "URLPASSWORD", "QUERYSECRET"}},
	{channel("kind", "pushover", "token", "PO/TOKEN+12", "token2", "PO USER 12"), []string{"PO/TOKEN+12", "PO%2FTOKEN%2B12", "PO USER 12", "PO+USER+12"}},
	{channel("kind", "pushbullet", "token", "o.PBTOKEN12"), []string{"o.PBTOKEN12"}},
	{channel("kind", "telegram", "token", "123456:TG TOKEN", "token2", "-1001234567"), []string{"123456:TG TOKEN", "123456:TG%20TOKEN", "-1001234567"}},
}

func sender(rt http.RoundTripper) *Sender { return &Sender{Client: &http.Client{Transport: rt}} }

func TestAServerThatEchoesTheRequestShowsNoSecret(t *testing.T) {
	for _, c := range secretChannels {
		kind := kindOf(c.c)
		for _, e := range []echo{{}, {before: strings.Repeat("x", 100) + " "}, {header: true}} {
			_, text := sender(e).Send(c.c, "error", "Title", "Message", "2026-12-19 10:00:00")
			if !e.header && (!strings.HasPrefix(text, "HTTP 500: ") || !strings.Contains(text, "e")) {
				t.Errorf("%s: %q", kind, text)
			}
			for _, s := range c.secrets {
				if strings.Contains(text, s) {
					t.Errorf("%s shows %q: %s", kind, s, text)
				}
			}
		}
	}
}

func TestASecretCutAtTheEndOfTheTextIsHidden(t *testing.T) {
	c := channel("kind", "gotify", "url", "https://go.test", "token", "GOTIFYTOKEN")
	for pad := 180; pad <= 200; pad++ {
		body := strings.Repeat("x", pad) + "GOTIFYTOKEN"
		_, text := sender(reply{500, body, nil}).Send(c, "error", "", "m", "ts")
		if strings.Contains(text, "GO") {
			t.Fatalf("pad %d: %s", pad, text[180:])
		}
	}
}

type reply struct {
	status int
	body   string
	header http.Header
}

func (r reply) RoundTrip(*http.Request) (*http.Response, error) {
	h := r.header
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: r.status, Header: h, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

func TestTheServerTextIsLeftOutWhenASecretIsShort(t *testing.T) {
	short := []yamlrt.Map{
		channel("kind", "gotify", "url", "https://go.test", "token", "abc"),
		channel("kind", "gotify", "url", "https://me:pw@go.test", "token", "GOTIFYTOKEN"),
		channel("kind", "ntfy", "url", "https://n.test/topic", "username", "u", "password", "pw"),
		channel("kind", "pushover", "token", "POTOKEN12345", "token2", "abc"),
		channel("kind", "pushbullet", "token", "abc"),
		channel("kind", "telegram", "token", "123456:TGTOKEN", "token2", "-100123"),
	}
	for _, c := range short {
		for _, r := range []reply{{500, "abc pw -100123", nil}, {400, `{"errors": ["abc pw -100123"]}`, nil}} {
			ok, text := sender(r).Send(c, "error", "", "m", "ts")
			if want := map[int]string{500: "HTTP 500", 400: "HTTP 400"}[r.status]; ok || text != want {
				t.Errorf("%s: %v %q", kindOf(c), ok, text)
			}
		}
		ok, text := sender(reply{200, "", http.Header{"X-Limit-App-Remaining": {"abc"}}}).Send(c, "error", "", "m", "ts")
		if !ok || text != "" {
			t.Errorf("%s: %v %q", kindOf(c), ok, text)
		}
	}
}

func TestAConnectionErrorNeverCarriesTheAddress(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	closed := srv.URL
	srv.Close()
	for _, u := range []string{closed + "/HOOKSECRET?q=abc", "nohost/HOOKSECRET", "ftp://h.test/HOOKSECRET", "http://h.test:99999999/HOOKSECRET", "http://[::1/HOOKSECRET", "http://a b/HOOKSECRET", "http://h.test/%zzHOOKSECRET"} {
		ok, text := NewSender().Send(channel("kind", "generic", "url", u), "error", "", "m", "ts")
		if ok || text == "" || strings.Contains(text, "HOOKSECRET") || strings.Contains(text, "abc") || strings.Contains(text, "Post ") {
			t.Errorf("%s: %v %q", u, ok, text)
		}
	}
	_, text := NewSender().Send(channel("kind", "generic", "url", closed+"/x"), "error", "", "m", "ts")
	if text != "connection refused" {
		t.Errorf("%q", text)
	}
}

func TestChannelsDoNotFollowRedirects(t *testing.T) {
	var stolen, hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { stolen.Add(1) }))
	defer target.Close()
	for _, status := range []int{301, 302, 303, 307, 308} {
		hop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Location", target.URL+"/stolen")
			w.WriteHeader(status)
		}))
		for _, kind := range []string{"discord", "slack", "ntfy", "generic", "unifiedpush", "gotify"} {
			c := channel("kind", kind, "url", hop.URL+"/hook", "username", "u", "password", "channel-password-1", "token", "channel-token-12345")
			if ok, text := NewSender().Send(c, "info", "", "m", "ts"); ok || !strings.HasPrefix(text, "HTTP 30") {
				t.Errorf("%s: %v %q", kind, ok, text)
			}
		}
		hop.Close()
	}
	if hits.Load() != 30 || stolen.Load() != 0 {
		t.Fatalf("%d requests, %d followed", hits.Load(), stolen.Load())
	}
}

func TestASlowServerIsGivenUp(t *testing.T) {
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			w.WriteHeader(500)
			w.(http.Flusher).Flush()
		}
		<-stop
	}))
	defer srv.Close()
	defer close(stop)
	if tr := NewSender().Client.Transport.(*http.Transport); tr.ResponseHeaderTimeout != 5*time.Second || tr.TLSHandshakeTimeout != 5*time.Second || NewSender().Client.Timeout != 10*time.Second {
		t.Fatal("the send timeouts changed")
	}
	s := NewSender()
	s.Client.Transport.(*http.Transport).ResponseHeaderTimeout = 50 * time.Millisecond
	s.Client.Timeout = 200 * time.Millisecond
	start := time.Now()
	ok, text := s.Send(channel("kind", "generic", "url", srv.URL+"/head"), "info", "", "m", "ts")
	if ok || text != "timed out after 5s" {
		t.Errorf("%v %q", ok, text)
	}
	if ok, text = s.Send(channel("kind", "generic", "url", srv.URL+"/body"), "info", "", "m", "ts"); ok || text != "HTTP 500" {
		t.Errorf("%v %q", ok, text)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("not given up")
	}
}

type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	if e.read += len(p); e.read > 64<<20 {
		return 0, io.EOF
	}
	return len(p), nil
}

func (e *endless) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 500, Header: http.Header{}, Body: io.NopCloser(e)}, nil
}

func TestAnEndlessAnswerIsNotReadToTheEnd(t *testing.T) {
	e := &endless{}
	if ok, _ := sender(e).Send(channel("kind", "generic", "url", "https://h.test/x"), "info", "", "m", "ts"); ok || e.read > 2<<20 {
		t.Fatalf("read %d bytes", e.read)
	}
}

func TestALogLineStaysOneLine(t *testing.T) {
	var out bytes.Buffer
	st := &Store{Warn: log.New(&out, "", 0), Sender: sender(reply{500, "bad\r\x1b[31m\u2028x", nil})}
	c := append(channel("kind", "generic", "url", "https://h.test/x"), yamlrt.Item{Key: "name", Value: "a\nFAKE LINE"})
	if st.Deliver(c, "info", "m", "ts", "") {
		t.Fatal("a 500 counts as delivered")
	}
	if got := out.String(); strings.Count(got, "\n") != 1 || strings.ContainsAny(got, "\r\x1b\u2028") {
		t.Fatalf("%q", got)
	}
}

func TestLongAnswersAreCut(t *testing.T) {
	_, text := sender(reply{500, strings.Repeat("\u5b57", 3<<20), nil}).Send(channel("kind", "generic", "url", "https://h.test/x"), "info", "", "m", "ts")
	if n := len([]rune(text)); n != len("HTTP 500: ")+200 {
		t.Fatalf("%d", n)
	}
}

func TestAValueOfTheAddressIsHiddenInEveryForm(t *testing.T) {
	c := channel("kind", "ntfy", "url", "https://n.test/a%2Fsecret%2Ftopic?auth=QUERY%2FSECRET")
	for _, shown := range []string{"QUERY%2FSECRET", "QUERY/SECRET", "a%2Fsecret%2Ftopic", "a/secret/topic"} {
		if got := Scrub(c, "x "+shown+" y"); got != "x *** y" {
			t.Errorf("%s: %q", shown, got)
		}
	}
}

func TestAPasswordWithASlashIsNeverPartOfAnError(t *testing.T) {
	for _, address := range []string{"https://user:LONGpa/ssword@push.test/g", "https://user:/LONGpassword@push.test/g"} {
		_, err := (&Sender{}).post(address, nil, "", nil, nil, nil)
		if err == nil || err.Error() != reach.CredentialText {
			t.Errorf("%s: %v", address, err)
		}
	}
}
