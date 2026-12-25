package agentrole

import (
	"context"
	"sync"
)

type tasks struct {
	mu   sync.Mutex
	n    int
	idle chan struct{}
}

func (t *tasks) begin() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.n == 0 {
		t.idle = make(chan struct{})
	}
	t.n++
}

func (t *tasks) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.n--; t.n == 0 {
		close(t.idle)
	}
}

func (t *tasks) wait(ctx context.Context) bool {
	for {
		t.mu.Lock()
		n, idle := t.n, t.idle
		t.mu.Unlock()
		if n == 0 {
			return true
		}
		select {
		case <-idle:
		case <-ctx.Done():
			return false
		}
	}
}

func (a *App) background(work func(context.Context)) {
	a.tasks.begin()
	go func() {
		defer a.tasks.end()
		defer func() {
			if v := recover(); v != nil {
				a.log.Printf("a background task stopped: %v", v)
			}
		}()
		work(a.ctx)
	}()
}
