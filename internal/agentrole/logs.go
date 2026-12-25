package agentrole

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/logtail"
)

const (
	defaultLogLines = 100
	maxLogLines     = 50000
)

type logsArea interface {
	read(http.ResponseWriter, *call)
}

type logs struct{ *App }

func newLogs(a *App) logsArea { return &logs{a} }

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

func (s *logs) read(w http.ResponseWriter, c *call) {
	limit := defaultLogLines
	if values, given := c.URL.Query()["lines"]; given {
		n, err := strconv.Atoi(strings.TrimSpace(values[0]))
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_lines", nil, "Invalid lines parameter")
			return
		}
		limit = min(n, maxLogLines)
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
