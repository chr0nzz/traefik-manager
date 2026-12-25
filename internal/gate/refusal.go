package gate

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

const (
	CodeBadRequest = "bad_request"
	CodeTooLarge   = "too_large"
	CodeTryAgain   = "try_again"
)

func (c *Call) Refuse(status int, code, text string) bool {
	if c.refusal == nil {
		c.refusal = &refusal{status: status, code: code, text: text}
	}
	return false
}

func (c *Call) RefuseWith(r Reply) bool {
	if c.refusal == nil {
		c.refusal = &refusal{reply: &r}
	}
	return false
}

func (c *Call) RefuseField(name string) bool {
	return c.Refuse(http.StatusBadRequest, CodeBadRequest, i18n.Render(&i18n.Spec{ID: "The value of %(field)s is not valid",
		Params: []i18n.Param{{Key: "field", Value: name}}}, c.T()))
}

func (c *Call) RefuseObject() bool {
	return c.Refuse(http.StatusBadRequest, CodeBadRequest, c.T().Gettext("The request body must be a JSON object"))
}

func (c *Call) Refusal() Reply { return c.refusalReply() }

func (c *Call) RefusalText() string {
	if c.refusal == nil {
		return ""
	}
	if c.refusal.reply == nil {
		return c.refusal.text
	}
	var said struct {
		Message string `json:"message"`
	}
	json.Unmarshal(c.refusal.reply.Body, &said)
	return said.Message
}

func (c *Call) Refused() bool { return c.refusal != nil }

type refusal struct {
	status int
	code   string
	text   string
	reply  *Reply
}

var statusTitles = map[int]string{400: "Bad Request", 404: "Not Found", 409: "Conflict", 413: "Content Too Large", 502: "Bad Gateway", 503: "Service Unavailable"}

func (c *Call) refusalReply() Reply {
	r := c.refusal
	if r == nil {
		r = &refusal{status: http.StatusServiceUnavailable, code: CodeTryAgain, text: c.T().Gettext("Traefik Manager could not finish this request right now. Try again")}
	}
	if r.reply != nil {
		return *r.reply
	}
	q := c.q
	if strings.HasPrefix(q.pathInfo, "/api/") || joinHeader(q.r.Header, "X-Requested-With") == "fetch" || isJSON(q.r.Header) {
		return JSONReply(r.status, map[string]any{"ok": false, "error": r.text, "message": r.text, "code": r.code})
	}
	return HTMLError(r.status, statusTitles[r.status], r.text)
}

func pyReplace(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			n = badLength(s[i:])
		}
		b.WriteRune(r)
		i += n
	}
	return b.String()
}

func badLength(s string) int {
	c := s[0]
	lo, hi, want := byte(0x80), byte(0xbf), 0
	switch {
	case c >= 0xc2 && c <= 0xdf:
		want = 1
	case c >= 0xe0 && c <= 0xef:
		want = 2
		if c == 0xe0 {
			lo = 0xa0
		} else if c == 0xed {
			hi = 0x9f
		}
	case c >= 0xf0 && c <= 0xf4:
		want = 3
		if c == 0xf0 {
			lo = 0x90
		} else if c == 0xf4 {
			hi = 0x8f
		}
	}
	n := 1
	for n <= want && n < len(s) && s[n] >= lo && s[n] <= hi {
		lo, hi = 0x80, 0xbf
		n++
	}
	return n
}
