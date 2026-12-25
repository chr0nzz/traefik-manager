package gate

import (
	"net/url"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type Form [][2]string

func (f Form) Lookup(name string) (string, bool) {
	for _, field := range f {
		if field[0] == name {
			return field[1], true
		}
	}
	return "", false
}

func (f Form) Get(name string) string {
	v, _ := f.Lookup(name)
	return v
}

func (c *Call) Form() (Form, bool) {
	switch mimetype(c.q.r.Header.Get("Content-Type")) {
	case "application/x-www-form-urlencoded":
		if len(c.Body) == 0 {
			return nil, true
		}
		if fields, ok := formFields(c.Body); ok {
			return fields, true
		}
		return nil, c.refuseForm()
	case "multipart/form-data":
		fields, bad := multipartFields(c.q.r.Header, c.Body)
		if bad == formTooLarge {
			return nil, c.Refuse(413, CodeTooLarge, c.T().Gettext("The request is too large"))
		}
		if bad != formRead {
			return nil, c.refuseForm()
		}
		return fields, true
	}
	return nil, true
}

func (c *Call) refuseForm() bool {
	return c.Refuse(400, CodeBadRequest, c.T().Gettext("The form in this request is broken or cut off. Reload the page and try again."))
}

func (c *Call) Args() url.Values {
	out := url.Values{}
	for _, field := range parseQSL(c.q.r.URL.RawQuery) {
		out.Add(field[0], field[1])
	}
	return out
}

func (c *Call) Query(name string) (string, bool) {
	return queryFirst(c.q.r.URL.RawQuery, name)
}

func (c *Call) CSRFRefusal() *Reply {
	if c.q.csrfOK() {
		if c.Refused() {
			r := c.Refusal()
			return &r
		}
		return nil
	}
	c.Warn().Printf(csrfFailed, c.Remote())
	r := c.q.csrfRefusal()
	return &Reply{Status: r.status, Ctype: r.ctype, Body: r.body}
}

func (c *Call) ClearSession() { c.q.clear() }

func (c *Call) Rates() *auth.RateStore { return c.q.g.rates }
