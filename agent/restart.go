package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	proxyCheckTTL     = 5 * time.Minute
	proxyCheckTimeout = 3 * time.Second
)

const restartWindow = time.Minute

type restartLimiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
	now  func() time.Time
}

func (l *restartLimiter) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *restartLimiter) recent(caller string, now time.Time) []time.Time {
	kept := l.seen[caller][:0]
	for _, t := range l.seen[caller] {
		if now.Sub(t) < restartWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.seen, caller)
		return nil
	}
	l.seen[caller] = kept
	return kept
}

const restartTotalKey = "*"

func (l *restartLimiter) waitFor(key string, limit int, now time.Time) time.Duration {
	if limit <= 0 {
		return 0
	}
	recent := l.recent(key, now)
	if len(recent) < limit {
		return 0
	}
	return restartWindow - now.Sub(recent[len(recent)-limit])
}

type restartSlot struct {
	l    *restartLimiter
	keys []string
	at   time.Time
}

func (l *restartLimiter) take(caller string, perCaller, total int) (*restartSlot, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil || len(l.seen) >= maxLimiterEntries {
		l.seen = map[string][]time.Time{}
	}
	now := l.clock()
	callerKey := "ip:" + caller
	wait := l.waitFor(callerKey, perCaller, now)
	if w := l.waitFor(restartTotalKey, total, now); w > wait {
		wait = w
	}
	if wait > 0 {
		return nil, wait
	}
	slot := &restartSlot{l: l, at: now}
	if perCaller > 0 {
		slot.keys = append(slot.keys, callerKey)
	}
	if total > 0 {
		slot.keys = append(slot.keys, restartTotalKey)
	}
	for _, key := range slot.keys {
		l.seen[key] = append(l.seen[key], now)
	}
	return slot, 0
}

func (s *restartSlot) settle(restarted bool) {
	if s == nil || restarted {
		return
	}
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	for _, key := range s.keys {
		times := s.l.seen[key]
		for i := len(times) - 1; i >= 0; i-- {
			if times[i].Equal(s.at) {
				s.l.seen[key] = append(times[:i:i], times[i+1:]...)
				break
			}
		}
		if len(s.l.seen[key]) == 0 {
			delete(s.l.seen, key)
		}
	}
}

func (a *App) takeRestart(w http.ResponseWriter, r *http.Request) (*restartSlot, bool) {
	slot, wait := a.restarts.take(restartCaller(r), a.cfg.RestartLimit, a.cfg.RestartTotalLimit)
	if wait <= 0 {
		return slot, true
	}
	seconds := int((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	jsonErrorCode(w, "restart_rate_limited", map[string]any{"seconds": seconds},
		fmt.Sprintf("Traefik was restarted several times in a row. Try again in %d s.", seconds), http.StatusTooManyRequests)
	return nil, false
}

func restartCaller(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

type restartState struct {
	mu        sync.Mutex
	err       string
	checkMu   sync.Mutex
	checkedAt time.Time
	tooOpen   bool
}

func (s *restartState) set(err string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *restartState) lastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

func (a *App) usesDockerProxy() bool {
	return a.cfg.RestartMethod == "proxy" && a.cfg.DockerHost != "" && !strings.HasPrefix(a.cfg.DockerHost, "unix:")
}

func (a *App) proxyTooOpen() bool {
	if !a.usesDockerProxy() {
		return false
	}
	a.restart.checkMu.Lock()
	defer a.restart.checkMu.Unlock()
	if !a.restart.checkedAt.IsZero() && time.Since(a.restart.checkedAt) < proxyCheckTTL {
		return a.restart.tooOpen
	}
	a.restart.tooOpen = a.dockerListAllowed()
	a.restart.checkedAt = time.Now()
	return a.restart.tooOpen
}

func (a *App) dockerListAllowed() bool {
	ctx, cancel := context.WithTimeout(context.Background(), proxyCheckTimeout)
	defer cancel()
	client, baseURL := a.dockerClient()
	req, err := newOutboundRequest(ctx, http.MethodGet, baseURL+"/containers/json?limit=1", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (a *App) warnIfProxyTooOpen() {
	if a.proxyTooOpen() {
		log.Printf("The Docker socket proxy allows more than restarting Traefik. Set CONTAINERS=0, ALLOW_RESTARTS=1 and POST=1 on the proxy")
	}
}

func writeSignalFile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o644)
	if errors.Is(err, syscall.ELOOP) {
		return fmt.Errorf("%s is a link, a signal file must be a regular file", path)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err = f.WriteString("restart")
	return err
}
