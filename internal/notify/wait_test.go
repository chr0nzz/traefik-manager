package notify

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWaitSentWaitsForDeliveries(t *testing.T) {
	var held []func()
	s := &Store{Path: filepath.Join(t.TempDir(), "notifications.yml"), Async: func(f func()) { held = append(held, f) }}
	if !s.WaitSent(context.Background()) {
		t.Fatal("waits for nothing")
	}
	if !s.Add("info", Plain("one"), "config", true) || !s.Add("info", Plain("two"), "config", false) || len(held) != 1 {
		t.Fatalf("%d deliveries", len(held))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	if s.WaitSent(ctx) {
		t.Fatal("a delivery is not waited for")
	}
	go held[0]()
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !s.WaitSent(ctx) {
		t.Fatal("still waits")
	}
}
