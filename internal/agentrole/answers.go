package agentrole

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

const (
	writeTime  = 30 * time.Second
	writeChunk = 64 << 10
)

type timedWriter struct {
	http.ResponseWriter
	limit time.Duration
}

func (w *timedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *timedWriter) more() {
	http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Now().Add(w.limit))
}

func (w *timedWriter) Write(p []byte) (int, error) {
	done := 0
	for {
		w.more()
		n, err := w.ResponseWriter.Write(p[done:min(len(p), done+writeChunk)])
		done += n
		if err != nil || done >= len(p) {
			return done, err
		}
	}
}

type keptAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (k *keptAnswer) Header() http.Header { return k.header }

func (k *keptAnswer) WriteHeader(status int) {
	if k.status == 0 {
		k.status = status
	}
}

func (k *keptAnswer) Write(p []byte) (int, error) {
	k.WriteHeader(http.StatusOK)
	return k.body.Write(p)
}

func (a *App) withFiles(w http.ResponseWriter, work func(w http.ResponseWriter)) {
	k := &keptAnswer{header: http.Header{}}
	func() {
		a.files.Lock()
		defer a.files.Unlock()
		work(k)
	}()
	for name, values := range k.header {
		w.Header()[name] = values
	}
	if k.status != 0 {
		w.WriteHeader(k.status)
		w.Write(k.body.Bytes())
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func reply(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

func fail(w http.ResponseWriter, status int, code string, params map[string]any, text string) {
	body := map[string]any{"error": text, "code": code, "ok": false}
	if len(params) > 0 {
		body["params"] = params
	}
	writeJSON(w, status, body)
}

func detail(err error) map[string]any { return map[string]any{"detail": err.Error()} }

func readJSON(c *call, into any) error { return json.NewDecoder(c.Body).Decode(into) }

func notBuilt(w http.ResponseWriter) {
	fail(w, http.StatusNotImplemented, "not_available", nil, "not available in this build")
}
