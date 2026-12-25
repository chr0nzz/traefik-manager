package crowdsecapi

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	notConfigured = "CrowdSec not configured"
	noKey         = "No bouncer API key or client certificate. CrowdSec only accepts a bouncer key or a TLS client certificate on /v1/decisions, the machine token is refused there"
	maxHeader     = 1000
)

type API struct {
	Settings *settings.Store
	Client   *crowdsec.Client
	Notify   *notify.Store
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_cs_decisions":        view(a.decisions),
		"api_cs_decisions_search": view(a.search),
		"api_cs_summary":          view(a.summary),
		"api_cs_alerts":           view(a.alerts),
		"api_cs_add_decision":     writer{decide: a.add},
		"api_cs_unban":            writer{decide: a.unban},
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

type writer struct {
	decide func(c *gate.Call) (func(c *gate.Call) gate.Reply, bool)
}

func (w writer) Prepare(c *gate.Call) bool         { return true }
func (w writer) Limits(c *gate.Call) []*gate.Limit { return nil }
func (w writer) Serve(c *gate.Call) gate.Reply     { return c.State.(func(*gate.Call) gate.Reply)(c) }
func (w writer) Decide(c *gate.Call) bool {
	run, ok := w.decide(c)
	c.State = run
	return ok
}

func reply(status int, v any) (gate.Reply, bool) {
	b, err := crowdsec.AppendJSON(nil, v, true)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func problem(c *gate.Call, status int, msg string) (gate.Reply, bool) {
	return reply(status, yamlrt.Map{{Key: "error", Value: c.T().Gettext(msg)}})
}

func (a *API) query(c *gate.Call) (*crowdsec.Query, bool) {
	s, unreadable := a.Settings.LoadState()
	if s == nil || unreadable != "" {
		return nil, false
	}
	return a.Client.Query(c.Request().Context(), crowdsec.FromSettings(s, c.Getenv), c.Info(), c.Warn()), true
}

func wantsFull(vals url.Values) bool {
	v := vals.Get("full")
	return v == "1" || v == "true" || v == "yes"
}

func bouncer(q *crowdsec.Query) string {
	switch {
	case q.URL == "":
		return notConfigured
	case q.Key == "" && !q.HasCert():
		return noKey
	}
	return ""
}

func staleNote(s *crowdsec.Stale) *i18n.Spec {
	if s == nil {
		return nil
	}
	note := func(one, many string, n int64) *i18n.Spec {
		return &i18n.Spec{ID: one, Plural: &many, N: n, Params: []i18n.Param{{Key: "reason", Value: s.Reason}}}
	}
	switch {
	case s.Age >= 86400:
		return note("CrowdSec has not answered for %(num)d day, so these decisions are the last ones read and may be out of date. %(reason)s",
			"CrowdSec has not answered for %(num)d days, so these decisions are the last ones read and may be out of date. %(reason)s", s.Age/86400)
	case s.Age >= 3600:
		return note("CrowdSec has not answered for %(num)d hour, so these decisions are the last ones read and may be out of date. %(reason)s",
			"CrowdSec has not answered for %(num)d hours, so these decisions are the last ones read and may be out of date. %(reason)s", s.Age/3600)
	}
	return note("CrowdSec has not answered for %(num)d minute, so these decisions are the last ones read and may be out of date. %(reason)s",
		"CrowdSec has not answered for %(num)d minutes, so these decisions are the last ones read and may be out of date. %(reason)s", max(1, s.Age/60))
}

func headerText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ')
		case r > 0x7e:
			b.WriteByte('?')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()[:min(b.Len(), maxHeader)]
}

func markStale(r *gate.Reply, note *i18n.Spec) {
	if note != nil {
		r.Header = header("X-CS-Stale", headerText(i18n.Render(note, i18n.Null)))
	}
}

func shown(c *gate.Call, err error) string {
	var gone *crowdsec.Unavailable
	if errors.As(err, &gone) {
		return i18n.Render(gone.Spec, c.T())
	}
	return err.Error()
}

func failed(c *gate.Call, err error, what string) (gate.Reply, bool) {
	status := 500
	var gone *crowdsec.Unavailable
	if errors.As(err, &gone) {
		status = 502
		if gone.Status >= 400 {
			status = gone.Status
		}
	} else {
		c.Error().Print(what)
	}
	return reply(status, yamlrt.Map{{Key: "error", Value: shown(c, err)}})
}

func (a *API) decisions(c *gate.Call) (gate.Reply, bool) {
	q, ok := a.query(c)
	if !ok {
		return gate.Reply{}, false
	}
	if msg := bouncer(q); msg != "" {
		return problem(c, 503, msg)
	}
	rows, stale, err := q.Decisions(wantsFull(c.Args()))
	if err != nil {
		return failed(c, err, "CrowdSec decisions error")
	}
	r, ok := reply(200, rows)
	if note := staleNote(stale); note != nil {
		c.Warn().Printf("CrowdSec decisions served from a stale cache: %s", i18n.Render(note, i18n.Null))
		markStale(&r, note)
	}
	return r, ok
}

func (a *API) alerts(c *gate.Call) (gate.Reply, bool) {
	q, ok := a.query(c)
	if !ok {
		return gate.Reply{}, false
	}
	if q.URL == "" || (q.Key == "" && !q.HasMachine()) {
		return problem(c, 503, notConfigured)
	}
	rows, _, err := q.Alerts(wantsFull(c.Args()))
	if err != nil {
		return failed(c, err, "CrowdSec alerts error")
	}
	r, ok := reply(200, rows)
	capped := "0"
	if q.AlertLimit > 0 && int64(len(rows)) >= q.AlertLimit {
		capped = "1"
	}
	r.Header = header("X-CS-Alert-Limit", strconv.FormatInt(q.AlertLimit, 10), "X-CS-Alert-Capped", capped)
	return r, ok
}
