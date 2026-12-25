package monitor

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/notify"
)

const (
	Tick       = 15 * time.Second
	checkLimit = 5 * time.Minute
	stopLimit  = 15 * time.Second
	wrongClock = 86400
)

var errHangs = errors.New("it did not stop in time and is left out until it does")

type Alert struct {
	Type     string
	Message  notify.Message
	Category string
}

type Check struct {
	Name  string
	Every time.Duration
	Limit time.Duration
	Run   func(ctx context.Context, s *State) ([]Alert, error)
}

type Monitor struct {
	File   *File
	Checks []Check
	Ready  func() bool
	Raise  func(Alert)
	Now    func() time.Time
	Warn   *log.Logger
	Error  *log.Logger

	running sync.Mutex
	waiting bool
	hanging map[string]chan outcome
	stopped time.Duration
}

type outcome struct {
	found []Alert
	err   error
	lost  bool
}

func (m *Monitor) clock() float64 {
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	return float64(now().UnixMicro()) / 1e6
}

func (m *Monitor) settingsReady() bool {
	if m.Ready == nil || m.Ready() {
		m.waiting = false
		return true
	}
	if !m.waiting && m.Warn != nil {
		m.Warn.Printf("The background checks wait: the settings cannot be read")
	}
	m.waiting = true
	return false
}

func (m *Monitor) hangs(name string) bool {
	out, ok := m.hanging[name]
	if !ok {
		return false
	}
	select {
	case <-out:
		delete(m.hanging, name)
		return false
	default:
		return true
	}
}

func isDue(last any, now, every float64) bool {
	at, ok := number(last)
	return !ok || now-at >= every || at-now > wrongClock
}

func (m *Monitor) RunOnce(ctx context.Context, force bool) []Alert {
	m.running.Lock()
	defer m.running.Unlock()
	if ctx.Err() != nil || !m.settingsReady() {
		return nil
	}
	state := m.File.Read()
	due := state.Section("due")
	var alerts []Alert
	ran := false
	for _, c := range m.Checks {
		if ctx.Err() != nil {
			break
		}
		last, _ := due.Get(c.Name)
		start := m.clock()
		if !force && !isDue(last, start, c.Every.Seconds()) || m.hangs(c.Name) {
			continue
		}
		trial := state.copy()
		trial.before, trial.ranBefore = number(last)
		r := m.run(ctx, c, trial)
		if stopped := ctx.Err() != nil; stopped && (r.lost || r.err != nil) {
			break
		} else if !stopped {
			due.Set(c.Name, start)
		}
		ran = true
		if !r.lost {
			trial.Section("due").Replace(due.items())
			state.m = trial.m
		}
		if r.err != nil {
			if m.Error != nil {
				m.Error.Printf("Monitor check '%s' failed: %s", c.Name, notify.OneLine(r.err.Error()))
			}
			continue
		}
		alerts = append(alerts, r.found...)
	}
	if ran {
		m.File.Write(state)
	}
	for _, a := range alerts {
		m.raise(a)
	}
	return alerts
}

func (m *Monitor) raise(a Alert) {
	defer func() {
		if r := recover(); r != nil && m.Error != nil {
			m.Error.Printf("A monitor notification could not be raised: %s", notify.OneLine(fmt.Sprint(r)))
		}
	}()
	if m.Raise != nil {
		m.Raise(a)
	}
}

func (m *Monitor) run(ctx context.Context, c Check, s *State) outcome {
	limit := c.Limit
	if limit <= 0 {
		limit = checkLimit
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out := make(chan outcome, 1)
	go func() {
		r := outcome{lost: true}
		defer func() {
			if p := recover(); p != nil {
				r = outcome{lost: true, err: fmt.Errorf("%v", p)}
			}
			out <- r
		}()
		found, err := c.Run(ctx, s)
		r = outcome{found: found, err: err}
	}()
	select {
	case r := <-out:
		return r
	case <-ctx.Done():
	}
	wait := m.stopped
	if wait <= 0 {
		wait = stopLimit
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case r := <-out:
		return r
	case <-timer.C:
	}
	if m.hanging == nil {
		m.hanging = map[string]chan outcome{}
	}
	m.hanging[c.Name] = out
	return outcome{lost: true, err: errHangs}
}
