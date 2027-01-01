package routesapi

import (
	"context"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	watchEvery = time.Second
	watchAgain = 15 * time.Second
	farAhead   = moreTime + 60
)

type Background interface {
	Background(ctx context.Context, run func(c *gate.Call))
}

func (a *API) WatchPQ(ctx context.Context, g Background) {
	next, told := map[string]time.Time{}, map[string]bool{}
	tick := time.NewTicker(watchEvery)
	defer tick.Stop()
	for ctx.Err() == nil {
		if s, unreadable := a.Settings.LoadState(); s != nil && unreadable == "" {
			ledger, _ := dictSetting(s, "managed_middlewares")
			now := a.now()
			for server, until := range routes.Waiting(ledger) {
				if left := until - now.Unix(); left > 0 && left < ahead(ledger, server) || now.Before(next[server]) {
					continue
				}
				done := false
				g.Background(context.WithoutCancel(ctx), func(c *gate.Call) { done = a.goBack(c, server) })
				if done {
					delete(told, server)
					continue
				}
				if next[server] = now.Add(watchAgain); !told[server] && a.Notify != nil {
					a.Notify.Add("error", notify.Translated(why("Nobody confirmed post-quantum only, but Traefik Manager could not go back yet. It tries again")), "config", true)
					told[server] = true
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

func ahead(ledger yamlrt.Map, server string) int64 {
	if routes.NoteOf(ledger, server).Wait {
		return idleMost + readyTime + 60
	}
	return farAhead
}

func (a *API) goBack(c *gate.Call, server string) bool {
	ask := pqAsk{server: server, do: routes.PQBack, auto: true}
	st, ok := a.pqEdit(c, ask, &pqSetting{support: tlsnames.SupportOf(a.versionOnce(c, server)())}, pqPick{})
	if !ok {
		return false
	}
	if st.res == nil {
		return st.reply.Status == 200
	}
	if err := a.commit(c, st); err != nil {
		c.Error().Printf("Post-quantum only could not go back: %s", err)
		return false
	}
	st.held.replay(c)
	if st.note != nil && a.Notify != nil {
		a.Notify.Add(st.level, notify.Translated(st.note), "config", true)
	}
	return st.res.Status == 200
}
