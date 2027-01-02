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

	"github.com/chr0nzz/traefik-manager/internal/agentproxy"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	mostOldLines = 50000
	oldCountKept = 10 * time.Second
	oldCountWait = 20 * time.Second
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
	kept := a.old.of(st.agent.ID)
	if !take(ctx, kept.turn, oldCountWait) {
		busy := routesapi.Busy(c, context.DeadlineExceeded)
		return &busy
	}
	defer func() { <-kept.turn }()
	asked := st.agent.URL + "|" + strconv.FormatInt(lines, 10)
	if kept.report == nil || kept.asked != asked || time.Since(kept.at) > oldCountKept {
		report, no := a.readOldLog(ctx, c, st, lines)
		if no != nil || report == nil {
			return no
		}
		kept.asked, kept.at, kept.report = asked, time.Now(), report.Judge(a.versionOnce(c, st))
	}
	r := answer(http.StatusOK, kept.report.Body())
	return &r
}

func (a *API) readOldLog(ctx context.Context, c *gate.Call, st *proxied, lines int64) (*pqlog.Report, *gate.Reply) {
	shown, no := a.askAgentWith(ctx, c, st, "/api/traefik/logs", url.Values{"lines": {strconv.FormatInt(lines, 10)}}.Encode(), func(req *reach.Request) (*reach.Response, error) {
		resp, release, err := a.logs.send(ctx, a.Reach, st.agent.ID, req)
		c.OnDone(release)
		return resp, err
	})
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

const mostDays = 16 << 20

func (a *API) PqCount(c *gate.Call, id string) []byte {
	const path = "/api/logs/pq"
	st := &proxied{agent: a.find(id), path: path}
	if st.agent == nil {
		return nil
	}
	var ok bool
	if st.target, ok = agentproxy.Prepare(st.agent.URL, path, ""); !ok {
		return nil
	}
	ctx := c.Request().Context()
	resp, no := a.askAgent(ctx, c, st, path, "")
	if no != nil {
		return nil
	}
	if r := a.countForOldAgent(ctx, c, st, http.MethodGet, resp); r != nil {
		resp = &reach.Response{Status: r.Status, Body: r.Body}
	}
	if resp.Status != http.StatusOK {
		return nil
	}
	return resp.Body
}

func (a *API) DayCounts(ctx context.Context, id string) (d *pqlog.Daily, old, ok bool) {
	ag := a.find(id)
	if ag == nil {
		return nil, false, false
	}
	resp, err := a.Reach.Send(ctx, ag.Request(http.MethodGet, "/api/logs/pq?days=1", nil))
	if err != nil || resp.Status >= 500 || len(resp.Body) > mostDays {
		return nil, false, false
	}
	var said struct {
		Daily json.RawMessage `json:"daily"`
	}
	if json.Unmarshal(resp.Body, &said) != nil || said.Daily == nil {
		return nil, true, false
	}
	all := pqlog.NewDaily()
	if json.Unmarshal(said.Daily, all) != nil {
		return nil, false, false
	}
	clean := pqlog.NewDaily()
	clean.Add(all)
	clean.Filling = all.Filling
	return clean, false, true
}
