package traefikctl

import (
	"math"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
)

const (
	defaultCallerLimit = "3 per minute"
	defaultTotalLimit  = "10 per minute"
	limitName          = "traefik-restart"
	HostScope          = "host"
)

func AgentScope(id string) string { return "agent/" + id }

type Limits struct {
	Store *auth.RateStore

	mu     sync.Mutex
	caller []ratelimit.Item
	total  []ratelimit.Item
}

type taken struct {
	key     string
	expires float64
}

type Slot struct{ taken []taken }

func NewLimits(store *auth.RateStore, lookup func(string) (string, bool)) *Limits {
	read := func(name, def string) []ratelimit.Item {
		raw, set := lookup(name)
		text := ratelimit.FailureLimit(raw, set, def, nil)
		if text == "" {
			return nil
		}
		items, err := ratelimit.ParseMany(text)
		if err != nil {
			return nil
		}
		return items
	}
	return &Limits{Store: store, caller: read("RESTART_LIMIT", defaultCallerLimit), total: read("RESTART_TOTAL_LIMIT", defaultTotalLimit)}
}

func (l *Limits) Take(remote, scope string, now float64) (*Slot, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	slot, wait := &Slot{}, int64(0)
	for _, group := range []struct {
		items []ratelimit.Item
		who   string
	}{{l.caller, remote}, {l.total, "all"}} {
		for _, item := range group.items {
			key := item.Key(limitName, group.who+"/"+scope)
			count, expires := l.Store.IncrExpires(key, item.Expiry(), 1)
			slot.taken = append(slot.taken, taken{key, expires})
			if count > item.Amount {
				wait = max(wait, 1, int64(math.Ceil(expires-now)))
			}
		}
	}
	if wait > 0 {
		l.giveBack(slot)
		return nil, wait
	}
	return slot, 0
}

func (l *Limits) Note(remote, scope string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, item := range l.caller {
		l.Store.IncrExpires(item.Key(limitName, remote+"/"+scope), item.Expiry(), 1)
	}
	for _, item := range l.total {
		l.Store.IncrExpires(item.Key(limitName, "all/"+scope), item.Expiry(), 1)
	}
}

func (l *Limits) GiveBack(slot *Slot) {
	if slot == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.giveBack(slot)
}

func (l *Limits) giveBack(slot *Slot) {
	for _, t := range slot.taken {
		l.Store.GiveBack(t.key, t.expires)
	}
	slot.taken = nil
}
