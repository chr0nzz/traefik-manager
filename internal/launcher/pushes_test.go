package launcher

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
	"time"
)

func TestShutdownWaitsForGitPushes(t *testing.T) {
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	done := false
	finishPushes(&Config{GracefulAfter: 5 * time.Second}, func(ctx context.Context) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(20 * time.Millisecond):
			done = true
			return true
		}
	}, logger)
	if !done || logs.Len() != 0 {
		t.Fatalf("done %v, log %q", done, logs.String())
	}
	start := time.Now()
	finishPushes(&Config{GracefulAfter: 50 * time.Millisecond}, func(ctx context.Context) bool {
		<-ctx.Done()
		return false
	}, logger)
	if time.Since(start) > 5*time.Second || !strings.Contains(logs.String(), "git backup is still running") {
		t.Fatalf("after %v, log %q", time.Since(start), logs.String())
	}
}
