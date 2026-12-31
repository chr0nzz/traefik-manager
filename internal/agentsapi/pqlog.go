package agentsapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	mostOldLines    = 50000
	oldCountsAtOnce = 2
	oldCountKept    = 10 * time.Second
	oldCountWait    = 20 * time.Second
	logsAtOnce      = 3
	smallLog        = 1 << 20
)

var (
	oldCountSlots = make(chan struct{}, oldCountsAtOnce)
	logSlots      = make(chan struct{}, logsAtOnce)
)

type oldCounts struct {
	mu     sync.Mutex
	agents map[string]*oldCount
}

type oldCount struct {
	turn   chan struct{}
	asked  string
	at     time.Time
	report *pqlog.Report
}

func (o *oldCounts) of(agent string) *oldCount {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.agents == nil {
		o.agents = map[string]*oldCount{}
	}
	if o.agents[agent] == nil {
		o.agents[agent] = &oldCount{turn: make(chan struct{}, 1)}
	}
	return o.agents[agent]
}

func take(ctx context.Context, slot chan struct{}) bool {
	select {
	case slot <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (st *proxied) logTurn(ctx context.Context, c *gate.Call, method string) (release func(), ok bool) {
	if method != http.MethodGet || !st.target.AccessLog() {
		return func() {}, true
	}
	wait, stop := context.WithTimeout(ctx, oldCountWait)
	defer stop()
	if !take(wait, logSlots) {
		return nil, false
	}
	release = sync.OnceFunc(func() { <-logSlots })
	c.OnDone(release)
	return release, true
}

func (a *API) countForOldAgent(ctx context.Context, c *gate.Call, st *proxied, method string, resp *reach.Response) *gate.Reply {
	if method != http.MethodGet || resp.Status != http.StatusNotFound || !st.target.PostQuantumLog() {
		return nil
	}
	lines := min(a.mostLines(), mostOldLines)
	if sent, given := c.Query("lines"); given {
		var ok bool
		if lines, ok = pqlog.AskedLines(sent, mostOldLines); !ok {
			r := answer(http.StatusBadRequest, map[string]any{"ok": false, "code": "invalid_lines", "error": tr(c, "Invalid lines parameter")})
			return &r
		}
	}
	busy := routesapi.Busy(c, context.DeadlineExceeded)
	wait, stop := context.WithTimeout(ctx, oldCountWait)
	defer stop()
	kept := a.old.of(st.agent.ID)
	if !take(wait, kept.turn) {
		return &busy
	}
	defer func() { <-kept.turn }()
	asked := st.agent.URL + "|" + strconv.FormatInt(lines, 10)
	if kept.report == nil || kept.asked != asked || time.Since(kept.at) > oldCountKept {
		if !take(wait, oldCountSlots) {
			return &busy
		}
		report, no := a.readOldLog(ctx, c, st, lines)
		<-oldCountSlots
		if no != nil || report == nil {
			return no
		}
		kept.asked, kept.at, kept.report = asked, time.Now(), report.Judge(a.versionOnce(c, st))
	}
	r := answer(http.StatusOK, kept.report.Body())
	return &r
}

func (a *API) readOldLog(ctx context.Context, c *gate.Call, st *proxied, lines int64) (*pqlog.Report, *gate.Reply) {
	shown, no := a.askAgent(ctx, c, st, "/api/traefik/logs", url.Values{"lines": {strconv.FormatInt(lines, 10)}}.Encode())
	if no != nil || shown.Status != http.StatusOK {
		return nil, no
	}
	report, problem, ok := oldLines(shown.Body)
	if !ok {
		return nil, nil
	}
	if problem {
		report = pqlog.Unknown(pqlog.NoPath)
		report.Source = "lines"
	}
	return report, nil
}

func oldLines(body []byte) (report *pqlog.Report, problem, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return nil, false, false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, false, false
		}
		if key != "lines" {
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return nil, false, false
			}
			problem = problem || key == "error" && string(v) != "null" && string(v) != `""`
			continue
		}
		if open, err := dec.Token(); err != nil || open != json.Delim('[') {
			return nil, false, false
		}
		all := pqlog.NewLines()
		for dec.More() {
			line, err := dec.Token()
			text, isText := line.(string)
			if err != nil || !isText {
				return nil, false, false
			}
			all.Add([]byte(text))
		}
		if _, err := dec.Token(); err != nil {
			return nil, false, false
		}
		report = all.Report()
	}
	_, err := dec.Token()
	return report, problem, err == nil && report != nil
}

func (a *API) mostLines() int64 {
	s := a.Settings.Load()
	steps, _ := settings.ParseLogLineSteps(value(s, "log_line_steps"))
	if steps == nil {
		steps = settings.DefaultLogLineSteps()
	}
	top := int64(1)
	for _, n := range steps {
		top = max(top, n.(int64))
	}
	return top
}

func value(m yamlrt.Map, key string) any {
	v, _ := m.Get(key)
	return v
}
