package agentrole

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const keptEvents = 100

type event struct {
	ID      int64  `json:"id"`
	At      int64  `json:"at"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

type eventLog struct {
	boot string

	mu    sync.Mutex
	last  int64
	items []event
}

func newEventLog() *eventLog {
	token := make([]byte, 16)
	rand.Read(token)
	return &eventLog{boot: hex.EncodeToString(token)}
}

func (e *eventLog) record(kind, message string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.last++
	e.items = append(e.items, event{ID: e.last, At: time.Now().Unix(), Kind: kind, Message: message})
	if len(e.items) > keptEvents {
		e.items = append([]event(nil), e.items[len(e.items)-keptEvents:]...)
	}
}

func (e *eventLog) since(id int64) ([]event, int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]event, 0, len(e.items))
	for _, item := range e.items {
		if item.ID > id {
			out = append(out, item)
		}
	}
	return out, e.last
}

func (a *App) failed(kind, format string, args ...any) {
	message := fmt.Sprintf(format, args...)
	a.log.Printf("%s: %s", kind, message)
	a.events.record(kind, message)
}

func (a *App) readEvents(w http.ResponseWriter, c *call) {
	var since int64
	query := c.URL.Query()
	if raw := query.Get("since"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			fail(w, http.StatusBadRequest, "invalid_since", nil, "since must be a non-negative integer")
			return
		}
		since = n
	}
	if boot := query.Get("boot"); boot != "" && boot != a.events.boot {
		since = 0
	}
	items, latest := a.events.since(since)
	reply(w, map[string]any{"events": items, "latest": latest, "boot": a.events.boot})
}
