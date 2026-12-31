package agentsapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const mostOldLines = 50000

func (a *API) countForOldAgent(ctx context.Context, c *gate.Call, st *proxied, method string, resp *reach.Response) *gate.Reply {
	if method != http.MethodGet || resp.Status != http.StatusNotFound || !st.target.PostQuantumLog() {
		return nil
	}
	lines := c.Request().URL.Query().Get("lines")
	if n, err := strconv.Atoi(lines); err != nil || n < 1 || n > mostOldLines {
		lines = strconv.FormatInt(a.mostLines(), 10)
	}
	shown, no := a.askAgent(ctx, c, st, "/api/traefik/logs", url.Values{"lines": {lines}}.Encode())
	if no != nil {
		return no
	}
	body, ok := decoded(shown.Body)
	list, _ := body.Get("lines")
	found, isList := list.([]any)
	if shown.Status != http.StatusOK || !ok || !isList {
		return nil
	}
	texts := make([]string, 0, len(found))
	for _, l := range found {
		if text, isText := l.(string); isText {
			texts = append(texts, text)
		}
	}
	report := pqlog.OfLines(texts)
	if problem, _ := body.Get("error"); settings.Truthy(problem) {
		report = pqlog.Unknown(pqlog.NoPath)
	}
	report.Source = "lines"
	r := answer(http.StatusOK, report.Judge(a.versionOnce(c, st)).Body())
	return &r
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
	return min(top, mostOldLines)
}

func value(m yamlrt.Map, key string) any {
	v, _ := m.Get(key)
	return v
}
