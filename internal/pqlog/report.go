package pqlog

import (
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
)

const (
	NoPath     = "no_path"
	Unreadable = "unreadable"
	NoRequests = "no_requests"
	NoTLS      = "no_tls"
	NotJSON    = "not_json"
	TooOld     = "too_old"
	NoField    = "no_field"
)

type Report struct {
	Source  string
	Whole   bool
	Stopped string
	Behind  bool
	Read    int64
	Size    int64
	Reason  string
	Version string
	t       *tally
}

func Unknown(reason string) *Report {
	return &Report{Source: "log", Reason: reason, t: newTally()}
}

func (m *memory) report(size int64) *Report {
	r := &Report{Source: "log", Whole: m.start == 0 && m.stopped == "", Stopped: m.stopped, Behind: size-m.end > window, Read: m.end - m.start, Size: size, t: m.tally}
	r.t = m.tally.copy()
	return r
}

func (t *tally) copy() *tally {
	out := *t
	out.rows, out.curves = make(map[string]*row, len(t.rows)), make(map[string]*curve, len(t.curves))
	for k, r := range t.rows {
		own := *r
		out.rows[k] = &own
	}
	for k, c := range t.curves {
		own := *c
		out.curves[k] = &own
	}
	return &out
}

func (r *Report) Known() bool { return r.t.pq+r.t.classic+r.t.other > 0 }

func (r *Report) Judge(version func() string) *Report {
	switch t := r.t; {
	case r.Reason != "" || r.Known():
	case t.without+t.unclear > 0:
		r.Reason = NoField
		if v := version(); v != "" {
			r.Version = strings.TrimPrefix(v, "v")
			if s := tlsnames.SupportOf(v); s.Known && !s.LogsCurve {
				r.Reason = TooOld
			}
		}
	case t.clf > 0:
		r.Reason = NotJSON
	case t.plain > 0:
		r.Reason = NoTLS
	case t.broken > 0:
		r.Reason = NotJSON
	default:
		r.Reason = NoRequests
	}
	return r
}

func moment(at int64) any {
	if at == 0 {
		return nil
	}
	return time.Unix(at, 0).UTC().Format(time.RFC3339)
}

func (n counts) body() map[string]any {
	return map[string]any{"pq": n.pq, "classic": n.classic, "other": n.other, "without": n.without}
}

func (r *Report) Body() map[string]any {
	t := r.t
	out := t.counts.body()
	rows := []any{}
	for _, x := range t.shownRows() {
		b := x.body()
		b["router"], b["entryPoint"], b["conflicted"] = x.router, x.entryPoint, x.conflicted
		b["first"], b["last"], b["lastClassic"] = moment(x.first), moment(x.last), moment(x.lastClassicAtSec)
		rows = append(rows, b)
	}
	found := make([]*curve, 0, len(t.curves))
	for _, c := range t.curves {
		found = append(found, c)
	}
	slices.SortFunc(found, func(a, b *curve) int {
		if a.n != b.n {
			return sign(b.n - a.n)
		}
		return strings.Compare(a.name, b.name)
	})
	curves := []any{}
	for _, c := range found {
		curves = append(curves, map[string]any{"name": c.name, "n": c.n, "pq": c.kind == postQuantum, "known": c.kind != unknownKind})
	}
	for k, v := range map[string]any{"ok": true, "known": r.Known(), "reason": r.Reason, "version": r.Version, "source": r.Source, "whole": r.Whole, "stopped": r.Stopped, "behind": r.Behind,
		"read": r.Read, "size": r.Size, "lines": t.lines, "broken": t.broken, "notJson": t.clf, "plain": t.plain, "unclear": t.unclear, "from": moment(t.from), "to": moment(t.to),
		"routers": rows, "rest": t.rest.body(), "curves": curves} {
		out[k] = v
	}
	return out
}
