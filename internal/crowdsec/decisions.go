package crowdsec

import (
	"errors"
	"math/big"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	pageSize = 1000
	maxPages = 200
)

func (q *Query) ResetDecisions() {
	q.mu.Lock()
	q.kept, q.keptAt, q.needFull, q.noStream = nil, "", "", false
	q.mu.Unlock()
	defer q.Store.Lock(DecisionsName)()
	q.Store.Drop(DecisionsName)
}

func (q *Query) readDecisions(print string) *Doc {
	q.mu.Lock()
	kept, at := q.kept, q.keptAt
	q.mu.Unlock()
	if kept != nil && kept.Print == print && q.Store.Stamp(DecisionsName) == at {
		d := *kept
		d.Items, d.Expires = kept.Items.Clone(), make(map[string]float64, len(kept.Expires))
		for k, v := range kept.Expires {
			d.Expires[k] = v
		}
		return &d
	}
	return q.read(DecisionsName, print, nil)
}

func (q *Query) setFull(print string) {
	q.mu.Lock()
	q.needFull = print
	q.mu.Unlock()
}

func (q *Query) fullNeeded(print string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.needFull == print
}

func (d *Doc) rows(now time.Time) []any {
	out := make([]any, 0, d.Items.Len())
	limit := seconds(now)
	d.Items.Each(func(key string, v any) {
		if at, ok := d.Expires[key]; ok && at <= limit {
			return
		}
		if m, ok := v.(yamlrt.Map); ok {
			out = append(out, m)
		}
	})
	return out
}

func (d *Doc) prune(now float64) bool {
	removed := false
	for key, at := range d.Expires {
		if at <= now {
			delete(d.Expires, key)
			removed = d.Items.Delete(key) || removed
		}
	}
	return removed
}

type valueKey struct{ value, kind string }

func kindKey(v any) string { return settings.PyRepr(v) }

func (d *Doc) apply(payload any, now float64) bool {
	added, deleted := get(payload, "new"), get(payload, "deleted")
	changed := false
	fresh := map[string]bool{}
	news, _ := added.([]any)
	for _, item := range news {
		id := get(item, "id")
		if id == nil {
			continue
		}
		key := settings.PyStr(id)
		d.Items.Set(key, item)
		fresh[key] = true
		delete(d.Expires, key)
		if secs, ok := durationSeconds(get(item, "duration")); ok {
			d.Expires[key] = now + secs
		}
		changed = true
	}
	var byValue map[valueKey][]string
	gone, _ := deleted.([]any)
	for _, item := range gone {
		if id := get(item, "id"); id != nil {
			key := settings.PyStr(id)
			changed = d.Items.Delete(key) || changed
			delete(d.Expires, key)
			continue
		}
		value, _ := get(item, "value").(string)
		if value == "" {
			continue
		}
		if byValue == nil {
			byValue = map[valueKey][]string{}
			d.Items.Each(func(key string, v any) {
				if held, ok := get(v, "value").(string); ok && !fresh[key] {
					k := valueKey{held, kindKey(get(v, "type"))}
					byValue[k] = append(byValue[k], key)
				}
			})
		}
		k := valueKey{value, kindKey(get(item, "type"))}
		for _, key := range byValue[k] {
			changed = d.Items.Delete(key) || changed
			delete(d.Expires, key)
		}
		delete(byValue, k)
	}
	return d.prune(now) || changed
}

func (q *Query) streamed(resp *reach.Response) (any, error) {
	if q.Agent != nil {
		return understood(resp, &streamShape{})
	}
	return decode(resp)
}

func (q *Query) page(resp *reach.Response) ([]any, error) {
	if q.Agent != nil {
		return agentRows(resp)
	}
	chunk, err := decode(resp)
	rows, _ := chunk.([]any)
	return rows, err
}

func (q *Query) stream(forceFull bool) ([]any, *Stale, error) {
	print, now := q.fingerprint(), q.now()
	doc := q.readDecisions(print)
	if !forceFull && q.fresh(doc, now) {
		return doc.rows(now), nil, nil
	}
	var unlock func()
	held := true
	if doc.Ready {
		unlock, held = q.Store.TryLock(DecisionsName)
	} else {
		unlock = q.Store.Lock(DecisionsName)
	}
	if held {
		defer unlock()
	}
	doc = q.readDecisions(print)
	if doc.Ready && (!held || (!forceFull && q.fresh(doc, now))) {
		return doc.rows(now), nil, nil
	}
	if !held {
		return nil, nil, &Unavailable{Spec: &i18n.Spec{ID: "The CrowdSec decision cache is being refreshed"}}
	}
	full := forceFull || !doc.Ready || doc.resyncDue(now) || q.fullNeeded(print)
	path := "/v1/decisions/stream"
	if full {
		path += "?startup=true"
	}
	resp, err := q.strict("GET", path, nil, MaxBody)
	if err != nil {
		var gone *Unavailable
		if errors.As(err, &gone) && gone.spent {
			q.setFull(print)
		}
		if doc.Ready && (q.Agent == nil || gone.http == 0 || gone.http >= 500) {
			return doc.rows(now), staleOf(doc, now, err), nil
		}
		return nil, nil, err
	}
	payload, err := q.streamed(resp)
	if err != nil {
		q.setFull(print)
		if doc.Ready {
			doc.Full = time.Time{}
			q.save(DecisionsName, doc, q.warn)
			if q.Agent == nil {
				return doc.rows(now), staleOf(doc, now, err), nil
			}
		}
		return nil, nil, err
	}
	if _, isMap := payload.(yamlrt.Map); !isMap && q.Agent == nil {
		q.setFull(print)
		return nil, nil, &Unavailable{Spec: &i18n.Spec{ID: "LAPI stream returned an unexpected payload"}}
	}
	next := *doc
	if full {
		next.Items, next.Expires = NewTable(0), map[string]float64{}
	}
	answered := q.now()
	changed := next.apply(payload, seconds(answered)) || full
	if q.writeDue(doc, now, changed) {
		next.Synced, next.Ready, next.Owner = now, true, q.Store.Owner()
		if full {
			next.Full = now
		}
		saved := q.save(DecisionsName, &next, q.warn)
		q.mu.Lock()
		q.kept, q.keptAt, q.needFull = nil, "", ""
		if !saved {
			next.Full = time.Time{}
			q.kept, q.keptAt = &next, q.Store.Stamp(DecisionsName)
		}
		q.mu.Unlock()
	}
	return next.rows(answered), nil, nil
}

func (q *Query) walk() ([]any, error) {
	var all []any
	cursor, left := new(big.Int), int64(MaxBody)
	for page := 1; page <= maxPages; page++ {
		resp, err := q.strict("GET", "/v1/decisions?limit=1000&id_gt="+cursor.String(), nil, left)
		if err != nil {
			if len(all) > 0 {
				q.warn.Printf("CrowdSec decisions walk failed at page %d, returning the %d rows already read", page, len(all))
				break
			}
			return nil, err
		}
		list, err := q.page(resp)
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			break
		}
		found := false
		for _, d := range list {
			if _, ok := d.(yamlrt.Map); ok {
				all = append(all, d)
			}
			if id, ok := Integer(get(d, "id")); ok && (!found || id.Cmp(cursor) > 0) {
				cursor, found = id, true
			}
		}
		if left -= int64(len(resp.Body)); !found || len(list) < pageSize || left <= 0 {
			break
		}
	}
	return all, nil
}

func (q *Query) streams() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.noStream
}

func active(rows []any, now time.Time) []any {
	out := make([]any, 0, len(rows))
	for _, d := range rows {
		if until, ok := get(d, "until").(string); ok {
			if t, ok := parseMoment(until); ok && t.Before(now) {
				continue
			}
		}
		out = append(out, d)
	}
	return out
}

func (q *Query) Decisions(forceFull bool) ([]any, *Stale, error) {
	if q.streams() {
		rows, stale, err := q.stream(forceFull)
		var gone *Unavailable
		if !errors.As(err, &gone) || (gone.http != 404 && gone.http != 405) {
			return scopedRows(active(rows, q.now())), stale, err
		}
		q.info.Print("CrowdSec LAPI has no /v1/decisions/stream, falling back to the paged walk")
		q.mu.Lock()
		q.noStream = true
		q.mu.Unlock()
	}
	rows, err := q.walk()
	return scopedRows(active(rows, q.now())), nil, err
}
