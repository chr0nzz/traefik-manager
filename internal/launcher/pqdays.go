package launcher

import (
	"context"
	"log"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
)

const (
	daysEvery  = 10 * time.Minute
	daysSoon   = 10 * time.Second
	daysOld    = 6 * time.Hour
	daysFirst  = 5 * time.Second
	daysAnswer = 20 * time.Second
)

type dayCounts struct {
	store  *pqlog.Store
	host   func(c *gate.Call) (*pqlog.Daily, bool)
	agent  func(ctx context.Context, id string) (d *pqlog.Daily, old, ok bool)
	agents *agentstore.Store
	warn   *log.Logger
	next   map[string]time.Time
}

func (k *dayCounts) run(ctx context.Context, g *gate.Gate) {
	k.next = map[string]time.Time{}
	timer := time.NewTimer(daysFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		g.Background(ctx, func(c *gate.Call) { k.once(ctx, c, time.Now()) })
		timer.Reset(daysFirst)
	}
}

func (k *dayCounts) once(ctx context.Context, c *gate.Call, now time.Time) {
	ids := map[string]bool{"": true}
	list, err := k.agents.Load()
	if err != nil {
		return
	}
	for _, a := range list {
		ids[a.Text("id")] = true
	}
	for id := range ids {
		if now.Before(k.next[id]) {
			continue
		}
		k.next[id] = now.Add(daysEvery)
		var d *pqlog.Daily
		ok, old := false, false
		if id == "" {
			d, ok = k.host(c)
		} else {
			limited, cancel := context.WithTimeout(ctx, daysAnswer)
			d, old, ok = k.agent(limited, id)
			cancel()
		}
		if old || ok {
			k.store.SetOld(id, old)
		}
		if old {
			k.next[id] = now.Add(daysOld)
		}
		if !ok {
			continue
		}
		if d.Filling {
			k.next[id] = now.Add(daysSoon)
		}
		if err := k.store.Put(id, d, now); err != nil {
			k.warn.Printf("The daily counts could not be saved: %s", err)
		}
	}
	if err := k.store.Only(ids); err != nil {
		k.warn.Printf("The daily counts could not be saved: %s", err)
	}
}
