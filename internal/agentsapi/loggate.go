package agentsapi

import (
	"context"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	logsPerAgent  = 3
	largePerAgent = 2
	largeLogs     = 3
	logWait       = 20 * time.Second
	largeWait     = 10 * time.Second
)

var largeSlots = make(chan struct{}, largeLogs)

type logGate struct {
	mu     sync.Mutex
	agents map[string]*agentLogs
}

type agentLogs struct{ calls, large chan struct{} }

func (g *logGate) of(agent string) *agentLogs {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.agents == nil {
		g.agents = map[string]*agentLogs{}
	}
	if g.agents[agent] == nil {
		g.agents[agent] = &agentLogs{calls: make(chan struct{}, logsPerAgent), large: make(chan struct{}, largePerAgent)}
	}
	return g.agents[agent]
}

func take(ctx context.Context, slot chan struct{}, wait time.Duration) bool {
	ctx, stop := context.WithTimeout(ctx, wait)
	defer stop()
	select {
	case slot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (g *logGate) send(ctx context.Context, to *reach.Client, agent string, req *reach.Request) (resp *reach.Response, release func(), err error) {
	own, held := g.of(agent), []chan struct{}{}
	release = sync.OnceFunc(func() {
		for _, slot := range held {
			<-slot
		}
	})
	if !take(ctx, own.calls, logWait) {
		return nil, release, reach.ErrBusy
	}
	defer func() { <-own.calls }()
	req.Large = func() bool {
		until := time.Now().Add(largeWait)
		for _, slot := range []chan struct{}{own.large, largeSlots} {
			if !take(ctx, slot, time.Until(until)) {
				return false
			}
			held = append(held, slot)
		}
		return true
	}
	resp, err = to.Send(ctx, req)
	return resp, release, err
}
