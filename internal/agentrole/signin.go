package agentrole

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	wrongKeysPerMinute = 300
	longKey            = 20
	unsignedBodyTime   = 30 * time.Second
	signedBodyTime     = 5 * time.Minute
	mainKeyText        = "Only the main key of this agent (TMA_API_KEY) can create or delete API keys. This request used an extra key."
)

func sentKey(r *http.Request) string {
	if key := strings.TrimSpace(r.Header.Get("X-Api-Key")); key != "" {
		return key
	}
	return strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
}

func (a *App) shortKey() bool { return len(a.cfg.APIKey) < longKey }

func (a *App) signIn(r *http.Request) (isMain, ok bool) {
	key := sentKey(r)
	if key == "" {
		return false, false
	}
	sent, wanted := sha256.Sum256([]byte(key)), sha256.Sum256([]byte(a.cfg.APIKey))
	if subtle.ConstantTimeCompare(sent[:], wanted[:]) == 1 {
		return true, true
	}
	return false, a.keys.valid(key)
}

func callerAddress(r *http.Request) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

func wrongKeyLimit(general int) int {
	if general > 0 {
		return min(general, wrongKeysPerMinute)
	}
	return wrongKeysPerMinute
}

func tooMany(w http.ResponseWriter) {
	fail(w, http.StatusTooManyRequests, "rate_limited", nil, "rate limit exceeded")
}

func limitBody(w http.ResponseWriter, r *http.Request, limit time.Duration) {
	if r.ContentLength != 0 {
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(limit))
	}
}

func (a *App) serveAPI(w *timedWriter, r *http.Request) {
	ip := callerAddress(r)
	short := a.shortKey()
	if short && (!a.requests.allow(ip) || !a.wrongKeys.allow(ip)) {
		tooMany(w)
		return
	}
	isMain, ok := a.signIn(r)
	if !ok {
		if !short && !a.wrongKeys.allow(ip) {
			tooMany(w)
			return
		}
		fail(w, http.StatusUnauthorized, "unauthorized", nil, "unauthorized")
		return
	}
	if short {
		a.wrongKeys.giveBack(ip)
	} else if !a.requests.allow(ip) {
		tooMany(w)
		return
	}
	limit := a.cfg.MaxBodyBytes
	if r.ContentLength > limit {
		fail(w, http.StatusRequestEntityTooLarge, "body_too_large", map[string]any{"limit": limit >> 20}, "request body too large")
		return
	}
	limitBody(w, r, a.signedBodyTime)
	r.Body = http.MaxBytesReader(w.Unwrap(), r.Body, limit)
	a.dispatch(w, &call{Request: r, MainKey: isMain})
}
