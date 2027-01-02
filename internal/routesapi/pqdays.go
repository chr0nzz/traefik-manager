package routesapi

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
)

const (
	seenShown = 5
	realUses  = 20
)

type pqSeen struct {
	Device string `json:"device"`
	Home   bool   `json:"home"`
	Ago    int    `json:"ago"`
}

type pqDays struct {
	*pqlog.Daily
	known bool
	today time.Time
}

func (a *API) pqDays(c *gate.Call, server string) *pqDays {
	d := &pqDays{Daily: pqlog.NewDaily(), today: a.now().UTC().Truncate(24 * time.Hour)}
	if a.Days != nil {
		d.Daily, d.known = a.Days.Of(server)
	}
	return d
}

func (d *pqDays) seen(routes []string, t *i18n.Translations) (out []pqSeen) {
	type key struct {
		code string
		home bool
	}
	latest := map[key]time.Time{}
	for day, rows := range d.Days {
		at, err := time.Parse(time.DateOnly, day)
		if err != nil {
			continue
		}
		for _, name := range routes {
			r := rows[name]
			if r == nil {
				continue
			}
			note := func(list map[string]*pqlog.Device, home bool) {
				for code, x := range list {
					if k := (key{code, home}); (home && x.OK || !home && x.Real >= realUses) && at.After(latest[k]) {
						latest[k] = at
					}
				}
			}
			note(r.Home, true)
			note(r.Away, false)
		}
	}
	out = []pqSeen{}
	for k, at := range latest {
		out = append(out, pqSeen{pqlog.DeviceName(k.code, t), k.home, int(d.today.Sub(at) / (24 * time.Hour))})
	}
	slices.SortFunc(out, func(a, b pqSeen) int {
		return cmp.Or(cmp.Compare(a.Ago, b.Ago), strings.Compare(a.Device, b.Device), cmp.Compare(b2i(b.Home), b2i(a.Home)))
	})
	return out[:min(len(out), seenShown)]
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *API) pqCounted(c *gate.Call, server string, p *pqSetting) map[string]any {
	d := a.pqDays(c, server)
	var requests, classic, bots int64
	from := ""
	for day, rows := range d.Days {
		if from == "" || day < from {
			from = day
		}
		for _, r := range rows {
			requests, classic = requests+r.PQ+r.Classic+r.Other, classic+r.Classic
		}
	}
	for day, n := range d.Left {
		bots += max(n, d.Bots[day])
	}
	for day, n := range d.Bots {
		if _, again := d.Left[day]; !again {
			bots += n
		}
	}
	reason, final := "", a.Days == nil
	if requests == 0 {
		for _, r := range readiness.Check(p.data.in, c.T()).Reasons {
			if strings.HasPrefix(r.Code, "count") || r.Code == "old_agent" {
				reason, final = r.Text, final || !slices.Contains([]string{"count_no_requests", "count_no_tls"}, r.Code)
			}
		}
	}
	return map[string]any{"known": requests > 0, "filling": d.Filling || !d.known && !final, "reason": reason, "from": from, "days": pqlog.KeptDays, "requests": requests, "classic": classic, "bots": bots, "names": d.Agents}
}
