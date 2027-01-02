package pqlog

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	maxRows  = 500
	maxName  = 253
	maxCurve = 32
	maxLabel = 64
	maxDays  = 800
	fewADay  = 2
	aDay     = 24 * 60 * 60
	conflict = "-conflicted-"
)

type counts struct{ pq, classic, other, without int64 }

func (n *counts) add(k kind, named bool) {
	switch {
	case !named:
		n.without++
	case k == postQuantum:
		n.pq++
	case k == classic:
		n.classic++
	default:
		n.other++
	}
}

type row struct {
	counts
	router, entryPoint            string
	conflicted                    int64
	left                          counts
	search                        int64
	first, last, lastClassicAtSec int64
}

type curve struct {
	name     string
	kind     kind
	n, stray int64
	left     int64
}

type day struct {
	counts
	first, last       int64
	all, since, until int64
	left              counts
	search            int64
}

type order struct {
	seen         bool
	older, later int64
}

func (o *order) blank() {
	if o.seen {
		o.later++
	} else {
		o.older++
	}
}

func (o order) then(next order) order {
	if !o.seen {
		next.older += o.older
		return next
	}
	return order{true, o.older, o.later + next.older + next.later}
}

type tally struct {
	counts
	lines, clf, broken, plain, unclear int64
	from, to                           int64
	rows                               map[string]*row
	curves                             map[string]*curve
	rest, stray, left                  counts
	bots, strayHome, search            int64
	days                               map[int64]*day
	order                              order
	key                                []byte
	second                             []byte
	secondAt                           int64
}

func newTally() *tally {
	return &tally{rows: map[string]*row{}, curves: map[string]*curve{}, days: map[int64]*day{}}
}

func (t *tally) readOlder(lines []byte) {
	later := t.order
	t.order = order{}
	t.read(lines)
	t.order = t.order.then(later)
}

func (t *tally) read(lines []byte) {
	for len(lines) > 0 {
		end := bytes.IndexByte(lines, '\n')
		if end < 0 {
			end = len(lines)
		}
		t.line(lines[:end])
		lines = lines[min(end+1, len(lines)):]
	}
}

func (t *tally) line(line []byte) {
	if line = bytes.TrimSpace(line); len(line) == 0 {
		return
	}
	if !isObject(line) {
		if t.clfLine(line) {
			t.lines++
			t.clf++
			t.order.blank()
		} else {
			t.broken++
		}
		return
	}
	var e entry
	if !scan(line, &e) {
		t.broken++
		return
	}
	t.lines++
	at := t.seconds(e.at)
	spread(&t.from, &t.to, at)
	switch {
	case len(e.curve) > 0:
	case len(e.version) > 0, string(e.scheme) == "https":
	case len(e.scheme) > 0:
		t.plain++
		return
	default:
		t.unclear++
		return
	}
	if e.ownTest() {
		return
	}
	named, stray := len(e.curve) > 0, e.stray()
	k := t.curveKind(e.curve, stray)
	if !named && bytes.HasPrefix(e.cipher, []byte("TLS_RSA_WITH_")) {
		k, named = classic, true
	}
	t.add(k, named)
	if stray {
		t.stray.add(k, named)
	}
	how := e.judged()
	t.judge(how, stray, k, named, e.curve)
	switch {
	case named:
		t.order.seen = t.order.seen || len(e.curve) > 0
		t.dayOf(at, k, stray, how)
	case !stray:
		t.order.blank()
	}
	r := t.rowOf(&e)
	if r == nil {
		t.rest.add(k, named)
		return
	}
	r.add(k, named)
	switch {
	case how == leftOut && !stray:
		r.left.add(k, named)
	case how == searchEngine && named && k == classic:
		r.search++
	}
	spread(&r.first, &r.last, at)
	if k == classic && how == decides {
		r.lastClassicAtSec = max(r.lastClassicAtSec, at)
	}
}

func (e *entry) stray() bool {
	return len(e.router) == 0 && (string(e.status) == "404" || string(e.status) == "421")
}

func (t *tally) judge(how judgement, stray bool, k kind, named bool, raw []byte) {
	switch {
	case how == leftOut:
		if t.bots++; stray {
			return
		}
		t.left.add(k, named)
		if c := t.curves[string(raw)]; c != nil && len(raw) > 0 {
			c.left++
		}
	case stray:
		t.strayHome++
	case how == searchEngine && named && k == classic:
		t.search++
	}
}

func (t *tally) dayOf(at int64, k kind, stray bool, how judgement) {
	if at <= 0 {
		return
	}
	d := t.days[at/aDay]
	if d == nil {
		if len(t.days) >= maxDays {
			oldest := slices.Min(slices.Collect(maps.Keys(t.days)))
			if at/aDay < oldest {
				return
			}
			delete(t.days, oldest)
		}
		d = &day{}
		t.days[at/aDay] = d
	}
	d.all++
	spread(&d.since, &d.until, at)
	if !stray {
		switch {
		case how == leftOut:
			d.left.add(k, true)
		case how == searchEngine && k == classic:
			d.search++
		}
		d.add(k, true)
		spread(&d.first, &d.last, at)
	}
}

func (t *tally) period() (from, to int64) {
	for _, few := range []int64{fewADay, 1} {
		for _, d := range t.days {
			if d.all >= few {
				spread(&from, &to, d.since)
				spread(&from, &to, d.until)
			}
		}
		if from != 0 {
			return from, to
		}
	}
	return t.from, t.to
}

func (t *tally) clfLine(line []byte) bool {
	open := bytes.IndexByte(line, '[')
	end := bytes.IndexByte(line, ']')
	if open < 0 || end < open || bytes.IndexByte(line[end:], '"') < 0 {
		return false
	}
	at, err := time.Parse("02/Jan/2006:15:04:05 -0700", string(line[open+1:end]))
	if err != nil {
		return false
	}
	spread(&t.from, &t.to, at.Unix())
	return true
}

func spread(from, to *int64, at int64) {
	if at == 0 {
		return
	}
	if *from == 0 || at < *from {
		*from = at
	}
	*to = max(*to, at)
}

func (t *tally) seconds(raw []byte) int64 {
	const second = len("2006-01-02T15:04:05")
	if len(raw) > second && len(raw) < 40 && raw[len(raw)-1] == 'Z' && bytes.Equal(raw[:second], t.second) {
		return t.secondAt
	}
	at, err := time.Parse(time.RFC3339Nano, string(raw[:min(len(raw), 40)]))
	if err != nil {
		return 0
	}
	if raw[len(raw)-1] == 'Z' && len(raw) > second {
		t.second, t.secondAt = append(t.second[:0], raw[:second]...), at.Unix()
	}
	return at.Unix()
}

func (t *tally) curveKind(raw []byte, stray bool) kind {
	more := int64(0)
	if stray {
		more = 1
	}
	if len(raw) == 0 {
		return unknownKind
	}
	if c := t.curves[string(raw)]; c != nil {
		c.n, c.stray = c.n+1, c.stray+more
		return c.kind
	}
	name := unquoted(raw)
	k := kindOf(name)
	if len(raw) <= maxLabel && len(t.curves) < maxCurve {
		t.curves[string(raw)] = &curve{name: name, kind: k, n: 1, stray: more}
	}
	return k
}

func (t *tally) rowOf(e *entry) *row {
	t.key = append(append(append(t.key[:0], e.entryPoint...), 0), e.router...)
	if r := t.rows[string(t.key)]; r != nil {
		if r.conflicted > 0 {
			r.conflicted++
		}
		return r
	}
	if len(e.router) > maxName+maxLabel || len(e.entryPoint) > maxName || len(t.rows) >= maxRows {
		return nil
	}
	r := &row{router: unquoted(e.router), entryPoint: unquoted(e.entryPoint)}
	if real, is := strings.CutPrefix(r.router, r.entryPoint+conflict); is && r.entryPoint != "" {
		r.router, r.conflicted = real, 1
	}
	t.rows[string(t.key)] = r
	return r
}

func (t *tally) shownRows() []row {
	merged := map[[2]string]*row{}
	for _, r := range t.rows {
		id := [2]string{r.entryPoint, r.router}
		m := merged[id]
		if m == nil {
			own := *r
			merged[id] = &own
			continue
		}
		m.pq, m.classic, m.other, m.without = m.pq+r.pq, m.classic+r.classic, m.other+r.other, m.without+r.without
		m.conflicted += r.conflicted
		m.left.pq, m.left.classic, m.left.other, m.left.without = m.left.pq+r.left.pq, m.left.classic+r.left.classic, m.left.other+r.left.other, m.left.without+r.left.without
		m.search += r.search
		spread(&m.first, &m.last, r.first)
		spread(&m.first, &m.last, r.last)
		m.lastClassicAtSec = max(m.lastClassicAtSec, r.lastClassicAtSec)
	}
	out := make([]row, 0, len(merged))
	for _, r := range merged {
		out = append(out, *r)
	}
	slices.SortFunc(out, func(a, b row) int {
		if d := b.classic - a.classic; d != 0 {
			return sign(d)
		}
		if d := (b.pq + b.other + b.without) - (a.pq + a.other + a.without); d != 0 {
			return sign(d)
		}
		return strings.Compare(a.entryPoint+"\x00"+a.router, b.entryPoint+"\x00"+b.router)
	})
	return out
}

func sign(d int64) int {
	if d < 0 {
		return -1
	}
	return 1
}
