package agentrole

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/logtail"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
)

const (
	defaultLogLines = 100
	maxLogLines     = 50000
)

type logsArea interface {
	read(http.ResponseWriter, *call)
	postQuantum(http.ResponseWriter, *call)
}

type logs struct {
	*App
	counter pqlog.Counter
	days    pqlog.Days
}

func newLogs(a *App) logsArea { return &logs{App: a} }

func tailLog(path string, limit int) ([]string, error) {
	f, st, err := fileio.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	found, err := logtail.Lines(f, st.Size(), int64(limit), logtail.MaxBytes)
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, len(found))
	for _, line := range found {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

func askedLines(w http.ResponseWriter, c *call, limit int) (int, bool) {
	if values, given := c.URL.Query()["lines"]; given {
		n, err := strconv.Atoi(strings.TrimSpace(values[0]))
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_lines", nil, "Invalid lines parameter")
			return 0, false
		}
		limit = min(n, maxLogLines)
	}
	return limit, true
}

func (s *logs) postQuantum(w http.ResponseWriter, c *call) {
	lines := int64(0)
	if values, given := c.URL.Query()["lines"]; given {
		var ok bool
		if lines, ok = pqlog.AskedLines(values[0], maxLogLines); !ok {
			fail(w, http.StatusBadRequest, "invalid_lines", nil, "Invalid lines parameter")
			return
		}
	}
	if c.URL.Query().Get("days") == "1" {
		out := map[string]any{"ok": true, "daily": nil}
		if s.cfg.AccessLogPath != "" {
			out["daily"] = s.days.Ask(s.cfg.AccessLogPath, time.Now())
		}
		reply(w, out)
		return
	}
	reply(w, s.counter.Answer(c.Context(), s.cfg.AccessLogPath, lines, func() string { return s.traefik.running(c.Context()) }))
}

func (s *logs) read(w http.ResponseWriter, c *call) {
	limit, ok := askedLines(w, c, defaultLogLines)
	if !ok {
		return
	}
	path := s.cfg.AccessLogPath
	if path == "" {
		reply(w, map[string]any{"error": "ACCESS_LOG_PATH not configured", "code": "access_log_missing", "lines": []any{}})
		return
	}
	lines, err := tailLog(path, limit)
	if err != nil {
		s.debugf("access log: %v", err)
		reply(w, map[string]any{"error": "Access log not found at " + path, "code": "access_log_not_found", "params": map[string]any{"path": path}, "lines": []any{}})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	e := json.NewEncoder(w)
	e.SetEscapeHTML(false)
	e.Encode(map[string]any{"lines": lines})
}
