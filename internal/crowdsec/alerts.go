package crowdsec

import (
	"math/big"
	"sort"
	"strconv"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func (q *Query) ResetAlerts() {
	defer q.Store.Lock(AlertsName)()
	q.Store.Drop(AlertsName)
}

func (q *Query) alertRows(path string) ([]any, error) {
	if q.Agent != nil {
		return q.agentAlerts(path)
	}
	var header map[string]string
	value := ""
	if q.HasMachine() {
		if value = q.login(); value == "" {
			return nil, &Unavailable{Status: 502, Spec: &i18n.Spec{ID: "CrowdSec machine login failed - check CROWDSEC_MACHINE_ID / " +
				"CROWDSEC_MACHINE_PASSWORD or the client certificate"}}
		}
		header = bearer(value)
	} else {
		header = map[string]string{"X-Api-Key": q.Key}
	}
	resp, err := q.send("GET", path, header, nil, MaxBody)
	if err == nil && resp.Status == 401 && value != "" {
		q.info.Print("CrowdSec refused the machine token on /v1/alerts, logging in again")
		q.dropToken(value)
		if value = q.login(); value != "" {
			resp, err = q.send("GET", path, bearer(value), nil, MaxBody)
		}
	}
	if err != nil {
		return nil, &Unavailable{Spec: unreachable(q.failure(err))}
	}
	if resp.Status >= 300 {
		return nil, &Unavailable{Status: resp.Status, Spec: &i18n.Spec{ID: "LAPI %(status)s: %(error)s",
			Params: []i18n.Param{{Key: "status", Value: int64(resp.Status)}, {Key: "error", Value: errorBody(resp)}}}}
	}
	v, err := decode(resp)
	if err != nil {
		return nil, err
	}
	rows, _ := v.([]any)
	return rows, nil
}

func (d *Doc) alerts() []any {
	out := make([]any, 0, d.Items.Len())
	d.Items.Each(func(_ string, v any) {
		if m, ok := v.(yamlrt.Map); ok {
			out = append(out, m)
		}
	})
	ByNewest(out)
	return scopedAlerts(out)
}

func trim(t *Table, limit int64) *Table {
	if limit <= 0 || int64(t.Len()) <= limit {
		return t
	}
	type row struct {
		key string
		v   any
		id  *big.Int
	}
	rows := make([]row, 0, t.Len())
	t.Each(func(key string, v any) {
		id, ok := new(big.Int).SetString(key, 10)
		if !ok {
			id = big.NewInt(-1)
		}
		rows = append(rows, row{key, v, id})
	})
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].id.Cmp(rows[j].id) > 0 })
	out := NewTable(int(limit))
	for _, r := range rows[:limit] {
		out.Set(r.key, r.v)
	}
	return out
}

func sameKeys(a, b *Table) bool {
	if a.Len() != b.Len() {
		return false
	}
	same := true
	a.Each(func(key string, _ any) { same = same && b.Has(key) })
	return same
}

func (q *Query) Alerts(forceFull bool) ([]any, *Stale, error) {
	limit, print, now := q.AlertLimit, q.fingerprint()+"|"+q.MachineID, q.now()
	doc := q.read(AlertsName, print, &limit)
	if !forceFull && q.fresh(doc, now) {
		return doc.alerts(), nil, nil
	}
	var unlock func()
	held := true
	if doc.Ready {
		unlock, held = q.Store.TryLock(AlertsName)
	} else {
		unlock = q.Store.Lock(AlertsName)
	}
	if held {
		defer unlock()
	}
	doc = q.read(AlertsName, print, &limit)
	if doc.Ready && (!held || (!forceFull && q.fresh(doc, now))) {
		return doc.alerts(), nil, nil
	}
	if !held {
		return nil, nil, &Unavailable{Spec: &i18n.Spec{ID: "The CrowdSec alert cache is being refreshed"}}
	}
	full := forceFull || !doc.Ready || doc.resyncDue(now)
	tail := "limit=" + strconv.FormatInt(limit, 10) + "&with_decisions=false"
	path, items := "/v1/alerts?"+tail, NewTable(0)
	if !full {
		path, items = "/v1/alerts?since="+strconv.FormatInt(doc.age(now)+60, 10)+"s&"+tail, doc.Items.Clone()
	}
	rows, err := q.alertRows(path)
	if err != nil {
		if _, gone := err.(*Unavailable); gone && doc.Ready {
			return doc.alerts(), staleOf(doc, now, err), nil
		}
		return nil, nil, err
	}
	for _, a := range rows {
		if id := get(a, "id"); id != nil {
			items.Set(settings.PyStr(id), a)
		}
	}
	if !full {
		items = trim(items, limit)
	}
	if q.writeDue(doc, now, full || !sameKeys(items, doc.Items)) {
		next := &Doc{Print: print, Limit: &limit, Items: items, Synced: now, Full: doc.Full, Ready: true, Owner: q.Store.Owner()}
		if full {
			next.Full = now
		}
		q.save(AlertsName, next, q.warn)
		doc = next
	}
	return doc.alerts(), nil, nil
}
