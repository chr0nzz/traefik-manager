package agentrole

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/logtail"
)

type logAnswer struct {
	Lines []string `json:"lines"`
	Code  string   `json:"code"`
}

func readLogOf(t *testing.T, path, query string) (logAnswer, int) {
	t.Helper()
	a := within(t, t.TempDir(), "ACCESS_LOG_PATH="+path)
	w := a.ask("GET", "/api/traefik/logs"+query, "", mainKey)
	var out logAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 || out.Lines == nil {
		t.Fatalf("%s: %d %v %.200s", path, w.Code, err, w.Body)
	}
	return out, w.Body.Len()
}

func logFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access.log")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOnlyARegularFileIsReadAsTheAccessLog(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip(err)
	}
	link := filepath.Join(dir, "link")
	os.Symlink(pipe, link)
	for _, path := range []string{pipe, link, "/dev/zero", dir, filepath.Join(dir, "none")} {
		done := make(chan logAnswer, 1)
		go func() { got, _ := readLogOf(t, path, ""); done <- got }()
		select {
		case got := <-done:
			if got.Code != "access_log_not_found" || len(got.Lines) != 0 {
				t.Errorf("%s: %+v", path, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still reading", path)
		}
	}
}

func TestNumberOfLogLines(t *testing.T) {
	var b strings.Builder
	for i := range 60000 {
		fmt.Fprintf(&b, "  %05d %s\t\r\n\n", i, strings.Repeat("a", 300))
	}
	path := logFile(t, b.String())
	for query, want := range map[string]int{"": 100, "?lines=5000": 5000, "?lines=50000": 50000, "?lines=99999": 50000} {
		got, _ := readLogOf(t, path, query)
		if len(got.Lines) != want || !strings.HasPrefix(got.Lines[0], fmt.Sprintf("%05d a", 60000-want)) || !strings.HasSuffix(got.Lines[want-1], "a") {
			t.Errorf("%q: %d lines", query, len(got.Lines))
		}
	}
}

func TestTheLogAnswerStaysWithinItsSize(t *testing.T) {
	for name, line := range map[string]string{"plain": strings.Repeat("x", 1<<20), "html": strings.Repeat("<>&", 1000), "broken": strings.Repeat("\xff", 1000), "quotes": strings.Repeat(`"\`, 1000)} {
		path := logFile(t, strings.Repeat(line+"\n", 25<<20/len(line)))
		got, size := readLogOf(t, path, "?lines=50000")
		if len(got.Lines) == 0 || size > logtail.MaxBytes+3*maxLogLines+1<<16 {
			t.Errorf("%s: %d lines, %d bytes", name, len(got.Lines), size)
		}
	}
}
