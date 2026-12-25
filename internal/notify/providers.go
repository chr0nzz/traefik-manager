package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	Timeout            = 5 * time.Second
	DefaultTitle       = "Traefik Manager"
	pushoverURL        = "https://api.pushover.net/1/messages.json"
	pushbulletURL      = "https://api.pushbullet.com/v2/pushes"
	pushoverTitleMax   = 250
	pushoverMessageMax = 1024
	telegramMax        = 4096
	maxResponseBytes   = 1 << 20
)

var requiredFields = map[string][]string{
	"discord": {"url"}, "slack": {"url"}, "ntfy": {"url"}, "generic": {"url"},
	"gotify": {"url", "token"}, "pushover": {"token", "token2"}, "pushbullet": {"token"},
	"telegram": {"token", "token2"}, "unifiedpush": {"url"},
}

func kindOf(c yamlrt.Map) string {
	return strings.ToLower(settings.PyStrip(settings.PyStr(orEmpty(field(c, "kind", nil)))))
}

func orEmpty(v any) any {
	if !settings.Truthy(v) {
		return ""
	}
	return v
}

func fieldStr(c yamlrt.Map, k string) string {
	return settings.PyStrip(settings.PyStr(orEmpty(field(c, k, nil))))
}

func MissingFields(c yamlrt.Map) []string {
	var out []string
	for _, f := range requiredFields[kindOf(c)] {
		if fieldStr(c, f) == "" {
			out = append(out, f)
		}
	}
	return out
}

type Sender struct {
	Client *http.Client
}

func NewSender() *Sender {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: Timeout}).DialContext,
		TLSHandshakeTimeout:   Timeout,
		ResponseHeaderTimeout: Timeout,
		DisableKeepAlives:     true,
	}
	return &Sender{Client: &http.Client{
		Transport:     tr,
		Timeout:       2 * Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type response struct {
	status int
	body   []byte
	header http.Header
}

var (
	errTimeout = errors.New("timeout")
	errNotHTTP = errors.New("the address does not start with http:// or https://")
)

func (s *Sender) post(target string, body []byte, ctype string, headers map[string]string, user, pass *string) (*response, error) {
	if err := reach.CheckSecretHeaders(headers); err != nil {
		return nil, err
	}
	if !reach.IsHTTP(strings.ToLower(target)) {
		return nil, errNotHTTP
	}
	if pyurl.OpenLogin(target) {
		return nil, &reach.CredentialError{}
	}
	req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", version.UserAgent())
	req.Header.Set("Accept", "*/*")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if user != nil {
		h, err := reach.BasicAuth(*user, *pass)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", h)
	}
	resp, err := s.Client.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, errTimeout
		}
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	return &response{status: resp.StatusCode, body: b, header: resp.Header}, nil
}

func legacyAuth(c yamlrt.Map) (*string, *string) {
	u := fieldStr(c, "username")
	if u == "" {
		return nil, nil
	}
	p := settings.PyStr(orEmpty(field(c, "password", nil)))
	return &u, &p
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func titleOf(t string) string {
	if t = settings.PyStrip(t); t != "" {
		return t
	}
	return DefaultTitle
}

func titled(kind, title string) string {
	label := titleOf(title)
	if label == DefaultTitle || kind == "gotify" || kind == "pushover" || kind == "telegram" || kind == "unifiedpush" {
		return label
	}
	return DefaultTitle + " - " + label
}

const snippetMax = 200

func httpError(c yamlrt.Map, r *response) string {
	status := "HTTP " + strconv.Itoa(r.status)
	if shortSecret(c) {
		return status
	}
	body := settings.PyStrip(strings.ToValidUTF8(string(r.body), "\ufffd"))
	if d := clip(strings.ReplaceAll(Scrub(c, body), "\n", " "), snippetMax); d != "" {
		return status + ": " + d
	}
	return status
}

func failureText(err error, target string) string {
	var outer *url.Error
	if errors.As(err, &outer) {
		err = outer.Err
	}
	return reach.FailureText(err, target, i18n.Null)
}

var discordColors = map[string]int64{"warning": 0xf0a500, "error": 0xf85149, "info": 0x58a6ff, "success": 0x3fb950}
var slackIcons = map[string]string{"warning": ":warning:", "error": ":x:", "success": ":white_check_mark:", "info": ":information_source:"}
var ntfyTags = map[string]string{"warning": "warning", "error": "rotating_light", "success": "white_check_mark", "info": "information_source"}

func orDefault[T any](m map[string]T, k string, def T) T {
	if v, ok := m[k]; ok {
		return v
	}
	return def
}

func GotifyURL(base string) string {
	b := strings.TrimRight(settings.PyStrip(base), "/") + "/"
	u, err := url.Parse(b)
	if err != nil {
		return b + "message"
	}
	return u.ResolveReference(&url.URL{Path: "message"}).String()
}

func pushoverPriority(c yamlrt.Map, typ string) int64 {
	def := int64(0)
	if typ == "error" {
		def = 1
	}
	raw, ok := c.Get("priority")
	if !ok || raw == nil || raw == "" {
		return def
	}
	var v int64
	switch x := raw.(type) {
	case int64:
		v = x
	case bool:
		if x {
			v = 1
		}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return def
		}
		v = int64(x)
	case string:
		n, err := strconv.ParseInt(strings.ReplaceAll(settings.PyStrip(x), "_", ""), 10, 64)
		if err != nil {
			return def
		}
		v = n
	default:
		return def
	}
	return max(-2, min(2, v))
}

func TelegramEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (s *Sender) Send(c yamlrt.Map, typ, title, msg, ts string) (bool, string) {
	ok, err := s.send(c, typ, title, msg, ts)
	return ok, Scrub(c, err)
}

func (s *Sender) send(c yamlrt.Map, typ, title, msg, ts string) (bool, string) {
	kind := kindOf(c)
	if _, known := requiredFields[kind]; !known {
		if kind == "" {
			return false, "channel has no kind"
		}
		return false, "unknown channel kind: " + kind
	}
	if missing := MissingFields(c); len(missing) > 0 {
		return false, "channel is missing " + strings.Join(missing, ", ")
	}
	if typ == "" {
		typ = "info"
	}
	var r *response
	var err error
	jsonPost := func(target string, payload yamlrt.Map, headers map[string]string, auth bool) {
		var u, p *string
		if auth {
			u, p = legacyAuth(c)
		}
		r, err = s.post(target, []byte(PyJSONDump(payload)), "application/json", headers, u, p)
	}
	switch kind {
	case "discord":
		jsonPost(fieldStr(c, "url"), yamlrt.Map{{Key: "embeds", Value: []any{yamlrt.Map{
			{Key: "title", Value: msg},
			{Key: "author", Value: yamlrt.Map{{Key: "name", Value: titled("discord", title)}}},
			{Key: "color", Value: orDefault(discordColors, typ, discordColors["info"])},
			{Key: "footer", Value: yamlrt.Map{{Key: "text", Value: DefaultTitle + " - " + ts}}},
		}}}}, nil, true)
	case "slack":
		jsonPost(fieldStr(c, "url"), yamlrt.Map{{Key: "text", Value: orDefault(slackIcons, typ, ":bell:") + " *" + DefaultTitle + "* - " + msg}}, nil, true)
	case "ntfy":
		prio := "3"
		if typ == "warning" || typ == "error" {
			prio = "4"
		}
		u, p := legacyAuth(c)
		r, err = s.post(fieldStr(c, "url"), []byte(msg), "", map[string]string{
			"X-Title": titled("ntfy", title), "X-Priority": prio, "X-Tags": orDefault(ntfyTags, typ, "bell"),
		}, u, p)
	case "unifiedpush":
		jsonPost(fieldStr(c, "url"), yamlrt.Map{{Key: "event", Value: typ}, {Key: "source", Value: titled("unifiedpush", title)},
			{Key: "message", Value: msg}, {Key: "timestamp", Value: ts}}, nil, false)
	case "generic":
		jsonPost(fieldStr(c, "url"), yamlrt.Map{{Key: "event", Value: typ}, {Key: "message", Value: msg}, {Key: "timestamp", Value: ts}}, nil, true)
	case "gotify":
		prio := int64(3)
		if typ == "error" {
			prio = 8
		} else if typ == "warning" {
			prio = 5
		}
		jsonPost(GotifyURL(fieldStr(c, "url")), yamlrt.Map{{Key: "title", Value: titleOf(title)}, {Key: "message", Value: msg},
			{Key: "priority", Value: prio}}, map[string]string{"X-Gotify-Key": fieldStr(c, "token")}, false)
	case "pushover":
		prio := pushoverPriority(c, typ)
		form := [][2]string{{"token", fieldStr(c, "token")}, {"user", fieldStr(c, "token2")},
			{"title", clip(titleOf(title), pushoverTitleMax)}, {"message", clip(msg, pushoverMessageMax)},
			{"priority", strconv.FormatInt(prio, 10)}}
		if prio == 2 {
			form = append(form, [2]string{"retry", "60"}, [2]string{"expire", "1800"})
		}
		if settings.Truthy(field(c, "html", nil)) {
			form = append(form, [2]string{"html", "1"})
		} else if settings.Truthy(field(c, "monospace", nil)) {
			form = append(form, [2]string{"monospace", "1"})
		}
		var b strings.Builder
		for i, kv := range form {
			if i > 0 {
				b.WriteByte('&')
			}
			b.WriteString(url.QueryEscape(kv[0]) + "=" + url.QueryEscape(kv[1]))
		}
		r, err = s.post(pushoverURL, []byte(b.String()), "application/x-www-form-urlencoded", nil, nil, nil)
		if err == nil {
			if r.status >= 300 {
				if d := pushoverErrors(r.body); d != "" && !shortSecret(c) {
					return false, d
				}
				return false, httpError(c, r)
			}
			if rem := settings.PyStrip(r.header.Get("X-Limit-App-Remaining")); rem != "" && !shortSecret(c) {
				return true, rem + " messages remaining this month"
			}
			return true, ""
		}
	case "pushbullet":
		jsonPost(pushbulletURL, yamlrt.Map{{Key: "type", Value: "note"}, {Key: "title", Value: titleOf(title)}, {Key: "body", Value: msg}},
			map[string]string{"Access-Token": fieldStr(c, "token")}, false)
	case "telegram":
		parts := []string{"<b>" + TelegramEscape(titleOf(title)) + "</b>"}
		if settings.PyStrip(msg) != "" {
			parts = append(parts, TelegramEscape(msg))
		}
		if settings.PyStrip(ts) != "" {
			parts = append(parts, TelegramEscape(ts))
		}
		payload := yamlrt.Map{{Key: "chat_id", Value: fieldStr(c, "token2")},
			{Key: "text", Value: clip(strings.Join(parts, "\n"), telegramMax)}, {Key: "parse_mode", Value: "HTML"}}
		if typ == "info" || typ == "success" {
			payload = append(payload, yamlrt.Item{Key: "disable_notification", Value: true})
		}
		jsonPost("https://api.telegram.org/bot"+fieldStr(c, "token")+"/sendMessage", payload, nil, false)
	}
	if err != nil {
		if errors.Is(err, errTimeout) {
			return false, "timed out after 5s"
		}
		return false, failureText(err, fieldStr(c, "url"))
	}
	if r.status >= 300 {
		return false, httpError(c, r)
	}
	return true, ""
}

func pushoverErrors(body []byte) string {
	var data map[string]any
	if json.Unmarshal(body, &data) != nil {
		return ""
	}
	list, _ := data["errors"].([]any)
	var out []string
	for _, e := range list {
		s := strOfJSON(e)
		if settings.PyStrip(s) != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "; ")
}

func strOfJSON(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

var secretURLKinds = map[string]bool{"discord": true, "slack": true, "ntfy": true, "generic": true, "unifiedpush": true}

const scrubMin = 8

func stored(c yamlrt.Map, k string) string { return settings.PyStr(orEmpty(field(c, k, nil))) }

func urlLogin(c yamlrt.Map) (info, pass, query string) {
	p, err := pyurl.Parse(stored(c, "url"))
	if err != nil {
		return "", "", ""
	}
	info = pyurl.Login(stored(c, "url"))
	_, pass, _ = strings.Cut(info, ":")
	return info, pass, p.Query
}

func shortSecret(c yamlrt.Map) bool {
	_, pass, _ := urlLogin(c)
	for _, s := range []string{fieldStr(c, "token"), fieldStr(c, "token2"), fieldStr(c, "password"), pass} {
		if n := len([]rune(s)); n > 0 && n < scrubMin {
			return true
		}
	}
	return false
}

func secretTexts(c yamlrt.Map) []string {
	var out []string
	for _, f := range []string{"token", "token2", "password"} {
		v := stored(c, f)
		out = append(out, v, settings.PyStrip(v), url.QueryEscape(settings.PyStrip(v)), url.PathEscape(settings.PyStrip(v)))
	}
	if user, pass := legacyAuth(c); user != nil {
		if h, err := reach.BasicAuth(*user, *pass); err == nil {
			out = append(out, strings.TrimPrefix(h, "Basic "))
		}
	}
	u := stored(c, "url")
	if u == "" {
		return out
	}
	info, pass, query := urlLogin(c)
	out = append(out, info, pass, query)
	for _, part := range strings.Split(query, "&") {
		_, value, _ := strings.Cut(part, "=")
		out = append(out, value)
		if plain, err := url.QueryUnescape(value); err == nil {
			out = append(out, plain)
		}
	}
	if !secretURLKinds[kindOf(c)] {
		return out
	}
	out = append(out, u)
	if p, err := pyurl.Parse(u); err == nil {
		for _, seg := range strings.Split(strings.Trim(p.Path, "/"), "/") {
			out = append(out, seg)
			if plain, err := url.PathUnescape(seg); err == nil {
				out = append(out, plain)
			}
		}
	}
	return out
}

func Scrub(c yamlrt.Map, text string) string {
	if text == "" {
		return text
	}
	uniq := map[string]bool{}
	var list []string
	for _, x := range secretTexts(c) {
		if len([]rune(x)) >= scrubMin && !uniq[x] {
			uniq[x] = true
			list = append(list, x)
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return len([]rune(list[i])) > len([]rune(list[j])) })
	for _, x := range list {
		text = strings.ReplaceAll(text, x, "***")
	}
	return text
}

func PyJSONDump(v any) string { return pyjson.Dump(v) }
