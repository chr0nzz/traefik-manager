package main

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"

	"golang.org/x/time/rate"
)

type contextKey string

const mainKeyUsed contextKey = "main key"

func (a *App) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("X-Api-Key"))
		if key == "" {
			key = strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}
		ip := remoteIP(r)
		if len(a.cfg.APIKey) < longKey && !a.wrongKeys.left(ip) {
			tooManyRequests(w)
			return
		}
		envKeyMatch := subtle.ConstantTimeCompare([]byte(key), []byte(a.cfg.APIKey)) == 1
		if !envKeyMatch && !a.keys.validate(key) {
			if !a.wrongKeys.allow(ip) {
				tooManyRequests(w)
				return
			}
			jsonErrorCode(w, "unauthorized", nil, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mainKeyUsed, envKeyMatch)))
	})
}

func (a *App) bodyLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := a.cfg.MaxBodyBytes
		if limit <= 0 {
			limit = 10 << 20
		}
		if r.ContentLength > limit {
			jsonErrorCode(w, "body_too_large", map[string]any{"limit": limit >> 20}, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

func (a *App) rateLimitMiddleware(next http.Handler) http.Handler {
	if a.cfg.RateLimit == 0 {
		return next
	}
	store := newLimiterStore(a.cfg.RateLimit)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !store.allow(remoteIP(r)) {
			tooManyRequests(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

const (
	wrongKeysPerMinute = 300
	longKey            = 20
)

func remoteIP(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return ip
}

func tooManyRequests(w http.ResponseWriter) {
	jsonErrorCode(w, "rate_limited", nil, "rate limit exceeded", http.StatusTooManyRequests)
}

func wrongKeyLimit(general int) int {
	if general > 0 {
		return min(general, wrongKeysPerMinute)
	}
	return wrongKeysPerMinute
}

func newLimiterStore(rpm int) *limiterStore {
	return &limiterStore{limiters: make(map[string]*rate.Limiter), rpm: rpm}
}

type limiterStore struct {
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	rpm      int
}

const maxLimiterEntries = 8192

func (s *limiterStore) allow(ip string) bool {
	return s == nil || s.of(ip).Allow()
}

func (s *limiterStore) left(ip string) bool {
	return s == nil || s.of(ip).Tokens() >= 1
}

func (s *limiterStore) of(ip string) *rate.Limiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.limiters[ip]
	if !ok {
		if len(s.limiters) >= maxLimiterEntries {
			s.limiters = make(map[string]*rate.Limiter)
		}
		rps := rate.Limit(float64(s.rpm) / 60.0)
		l = rate.NewLimiter(rps, s.rpm)
		s.limiters[ip] = l
	}
	return l
}

type perIPLimiter struct{}

func newPerIPLimiter(_ int) *perIPLimiter { return &perIPLimiter{} }
