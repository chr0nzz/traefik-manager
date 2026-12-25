package agentrole

import (
	"sync"
	"time"
)

const maxCallers = 8192

type bucket struct {
	left float64
	at   time.Time
}

type limiter struct {
	perMinute int
	now       func() time.Time

	mu      sync.Mutex
	callers map[string]*bucket
}

func newLimiter(perMinute int, now func() time.Time) *limiter {
	return &limiter{perMinute: perMinute, now: now, callers: map[string]*bucket{}}
}

func (l *limiter) refill(b *bucket, now time.Time) {
	limit := float64(l.perMinute)
	if gone := now.Sub(b.at).Minutes(); gone > 0 {
		b.left = min(limit, b.left+gone*limit)
		b.at = now
	}
}

func (l *limiter) allow(caller string) bool {
	if l.perMinute <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.callers[caller]
	if b == nil {
		l.makeRoom(now)
		b = &bucket{left: float64(l.perMinute), at: now}
		l.callers[caller] = b
	}
	l.refill(b, now)
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}

func (l *limiter) giveBack(caller string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.callers[caller]; b != nil {
		b.left = min(float64(l.perMinute), b.left+1)
	}
}

func (l *limiter) makeRoom(now time.Time) {
	if len(l.callers) < maxCallers {
		return
	}
	for caller, b := range l.callers {
		if l.refill(b, now); b.left >= float64(l.perMinute) {
			delete(l.callers, caller)
		}
	}
	if len(l.callers) >= maxCallers {
		clear(l.callers)
	}
}
