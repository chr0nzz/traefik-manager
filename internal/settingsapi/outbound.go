package settingsapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/flaskjson"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/secreturl"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const webhookMessage = "Traefik Manager webhook test"

type outRoute struct {
	prepare func(c *gate.Call, d yamlrt.Map) (any, bool)
	serve   func(c *gate.Call, st any) gate.Reply
}

func (r outRoute) Prepare(c *gate.Call) bool {
	b, ok := flaskjson.Read(c)
	if !ok {
		return false
	}
	v := flaskjson.Silent(b)
	d, isMap := v.(yamlrt.Map)
	if settings.Truthy(v) && !isMap {
		return c.RefuseObject()
	}
	st, ok := r.prepare(c, d)
	if !ok {
		return false
	}
	c.State = st
	return true
}

func (r outRoute) Limits(c *gate.Call) []*gate.Limit { return nil }

func (r outRoute) Serve(c *gate.Call) gate.Reply {
	if st, ready := c.State.(gate.Reply); ready {
		return st
	}
	return r.serve(c, c.State)
}

func runes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func pyQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			switch {
			case r < 0x20 || (r > 0x7e && r <= 0xffff):
				fmt.Fprintf(&b, `\u%04x`, r)
			case r > 0xffff:
				r -= 0x10000
				fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

type webhookState struct {
	url, wtype, user, pass string
}

func (a *API) prepareWebhookTest(c *gate.Call, d yamlrt.Map) (any, bool) {
	url := settings.PyStrip(settings.PyStr(get(d, "url", "")))
	wtype := settings.PyStrip(settings.PyStr(get(d, "webhook_type", "discord")))
	user := settings.PyStrip(settings.PyStr(get(d, "username", "")))
	pass := settings.PyStr(get(d, "password", ""))
	if strings.Contains(url, "***") {
		stored := a.Settings.Load()
		saved := settings.PyStrip(settings.PyStr(get(stored, "webhook_url", "")))
		kept, isBad := secreturl.Kept(url, saved, secreturl.MaskChannelURL("generic", saved))
		if isBad {
			return reply(400, map[string]any{"ok": false, "error": t(c, "Type the full URL, or leave the masked one unchanged")}), true
		}
		url = kept
		if pass == "" && pyLower(wtype) == kindKey(get(stored, "webhook_type", "")) {
			pass = settings.PyStr(get(stored, "webhook_password", ""))
			if user == "" {
				user = settings.PyStrip(settings.PyStr(get(stored, "webhook_username", "")))
			}
		}
	}
	if url == "" || !reach.IsHTTP(url) {
		return reply(400, map[string]any{"ok": false, "error": t(c, "Invalid URL")}), true
	}
	return webhookState{url: url, wtype: wtype, user: user, pass: pass}, true
}

func webhookRequest(st webhookState, ts string) *reach.Request {
	r := &reach.Request{Method: "POST", URL: st.url, Timeout: 5 * time.Second, Auth: st.user != "", User: st.user, Pass: st.pass,
		Header: map[string]string{"Content-Type": "application/json"}}
	switch st.wtype {
	case "discord":
		r.Body = []byte(`{"embeds": [{"title": ` + pyQuote(webhookMessage) + `, "color": 5809919, "footer": {"text": ` +
			pyQuote("Traefik Manager - "+ts) + `}}]}`)
	case "slack":
		r.Body = []byte(`{"text": ` + pyQuote(":information_source: *Traefik Manager* - "+webhookMessage) + `}`)
	case "ntfy":
		r.Header = map[string]string{"X-Title": "Traefik Manager", "X-Priority": "3", "X-Tags": "information_source"}
		r.Body = []byte(webhookMessage)
	default:
		r.Body = []byte(`{"event": "info", "message": ` + pyQuote(webhookMessage) + `, "timestamp": ` + pyQuote(ts) + `}`)
	}
	return r
}

func (a *API) serveWebhookTest(c *gate.Call, state any) gate.Reply {
	st := state.(webhookState)
	ctx := context.Background()
	if !reach.SSRFOK(ctx, a.Reach.Resolver, st.url) {
		return reply(400, map[string]any{"ok": false, "error": t(c, "Target address not allowed")})
	}
	ts := c.Now().In(time.Local).Format("2006-01-02 15:04:05")
	if _, err := a.Reach.Send(ctx, webhookRequest(st, ts)); err != nil {
		return reply(200, map[string]any{"ok": false, "error": webhookError(err, st, c.T())})
	}
	return reply(200, map[string]any{"ok": true})
}

func webhookError(err error, st webhookState, tr *i18n.Translations) string {
	text := reach.FailureText(err, st.url, tr)
	shown := notify.Scrub(yamlrt.Map{{Key: "kind", Value: "generic"}, {Key: "url", Value: st.url}, {Key: "password", Value: st.pass}}, text)
	return runes(shown, 120)
}

type connState struct {
	url, user, pass string
	withheld        bool
}

func (a *API) prepareTestConnection(c *gate.Call, d yamlrt.Map) (any, bool) {
	raw := settings.PyStrip(settings.PyStr(get(d, "url", "")))
	if strings.Contains(raw, "***") {
		saved := settings.PyStr(get(a.Settings.Load(), "traefik_api_url", ""))
		kept, isBad := secreturl.Kept(raw, saved, secreturl.MaskCredentials(saved))
		if isBad {
			return reply(400, map[string]any{"ok": false, "error": t(c, "Type the full URL, or leave the masked one unchanged")}), true
		}
		raw = kept
	}
	url := settings.PyStrip(raw)
	if !reach.IsHTTP(url) {
		return invalidAPIURL{raw: raw}, true
	}
	st := connState{url: url, user: settings.PyStrip(settings.PyStr(get(d, "user", ""))),
		pass: settings.PyStrip(settings.PyStr(get(d, "password", "")))}
	if st.pass == "" {
		stored := a.Settings.Load()
		if secreturl.SameAPIOrigin(url, settings.PyStr(get(stored, "traefik_api_url", ""))) {
			if st.user == "" {
				st.user = secreturl.OrEmpty(get(stored, "traefik_api_user", ""))
			}
			st.pass = settings.PyStr(get(stored, "traefik_api_password", ""))
		} else {
			st.withheld = settings.Truthy(get(stored, "traefik_api_password", ""))
		}
	}
	return st, true
}

type invalidAPIURL struct{ raw string }

func (a *API) serveTestConnection(c *gate.Call, state any) gate.Reply {
	if bad, isBad := state.(invalidAPIURL); isBad {
		a.Settings.SafeAPIURL(bad.raw)
		return reply(400, map[string]any{"ok": false, "error": t(c, "Invalid URL")})
	}
	st := state.(connState)
	if !reach.SSRFOK(context.Background(), a.Reach.Resolver, st.url) {
		return reply(400, map[string]any{"ok": false, "error": t(c, "Target address not allowed")})
	}
	c.Info().Printf("Connection test to %s by %s", settings.PyRepr(pyurl.ForLog(st.url)), c.Remote())
	return AskTraefik(c, a.Reach, TraefikLogin{URL: st.url, User: st.user, Pass: st.pass, Withheld: st.withheld})
}

type TraefikLogin struct {
	URL, User, Pass string
	Withheld        bool
}

func AskTraefik(c *gate.Call, client *reach.Client, st TraefikLogin) gate.Reply {
	fail := func(msg string) gate.Reply { return reply(200, map[string]any{"ok": false, "error": msg}) }
	skip := strings.ToLower(c.Getenv("TRAEFIK_INSECURE_SKIP_VERIFY"))
	req := &reach.Request{Method: "GET", URL: st.URL + "/api/version", Timeout: 4 * time.Second,
		Auth: st.User != "" && st.Pass != "", User: st.User, Pass: st.Pass,
		Insecure: skip == "true" || skip == "1" || skip == "yes"}
	resp, err := client.Send(context.Background(), req)
	if err != nil {
		var cred *reach.CredentialError
		if errors.As(err, &cred) {
			return fail(reach.FailureText(err, st.URL, c.T()))
		}
		kind := reach.Kind(err)
		if kind == "timeout" || kind == "read_timeout" {
			return fail(t(c, "Connection timed out - the API URL may be unreachable from the container"))
		}
		reason := reach.FailureText(err, st.URL, c.T())
		if kind == "tls" && reach.IsCertVerify(err) {
			return fail(tf(c, "TLS verification failed - the API certificate is not trusted. Mount your CA into /etc/ssl/certs/ca-certificates.crt or set TRAEFIK_INSECURE_SKIP_VERIFY=true. (%(error)s)",
				i18n.Param{Key: "error", Value: reach.CertVerifyText(err)}))
		}
		return fail(tf(c, "Connection error - check the URL and network. (%(error)s)", i18n.Param{Key: "error", Value: reason}))
	}
	switch {
	case resp.Status == 200:
		v, _ := pyjson.Loads(resp.Body)
		info, isMap := v.(yamlrt.Map)
		if !isMap {
			return fail(t(c, "Invalid JSON from the Traefik API"))
		}
		return reply(200, map[string]any{"ok": true, "version": jsonValue(get(info, "Version", "?"))})
	case resp.Status == 401 || resp.Status == 403:
		code := i18n.Param{Key: "status_code", Value: int64(resp.Status)}
		if st.Withheld {
			return fail(tf(c, "HTTP %(status_code)s - the saved password is only sent to the saved API URL, enter it to test this one", code))
		}
		return fail(tf(c, "HTTP %(status_code)s - check the API username and password", code))
	}
	return fail(tf(c, "HTTP %(status_code)s from %(url)s/api/version", i18n.Param{Key: "status_code", Value: int64(resp.Status)},
		i18n.Param{Key: "url", Value: secreturl.MaskCredentials(st.URL)}))
}
