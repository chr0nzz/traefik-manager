package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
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

func (l *restartLimiter) wait(caller string, limit int) time.Duration {
	if limit <= 0 {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		return 0
	}
	now := l.clock()
	recent := l.recent(caller, now)
	if len(recent) < limit {
		return 0
	}
	return restartWindow - now.Sub(recent[len(recent)-limit])
}

func (l *restartLimiter) record(caller string, limit int) {
	if limit <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil || len(l.seen) >= maxLimiterEntries {
		l.seen = map[string][]time.Time{}
	}
	now := l.clock()
	l.seen[caller] = append(l.recent(caller, now), now)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/containers/json?limit=1", nil)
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
