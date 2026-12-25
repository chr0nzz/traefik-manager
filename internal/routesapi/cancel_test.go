package routesapi

import (
	"context"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func TestListStopsReadingWhenTheRequestEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var read []string
	files, ok := readConfigs(ctx, []string{"a.yml", "b.yml", "c.yml"}, func(_ context.Context, _ *routes.Budget, p string) (*routes.Parsed, error) {
		read = append(read, p)
		cancel()
		return &routes.Parsed{}, nil
	})
	if ok || files != nil || len(read) != 1 {
		t.Fatalf("ok %v, files %v, read %v", ok, files, read)
	}
	files, ok = readConfigs(context.Background(), []string{"a.yml", "b.yml"}, func(_ context.Context, _ *routes.Budget, p string) (*routes.Parsed, error) {
		return &routes.Parsed{}, nil
	})
	if !ok || len(files) != 2 {
		t.Fatalf("ok %v, files %d", ok, len(files))
	}
}

func TestListBuildsShareTwoSlots(t *testing.T) {
	first, ok1 := acquireListSlot(context.Background())
	second, ok2 := acquireListSlot(context.Background())
	if !ok1 || !ok2 {
		t.Fatal("first two builds wait")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, ok := acquireListSlot(ctx); ok {
		t.Fatal("third build ran while two were running")
	}
	got := make(chan bool)
	go func() {
		release, ok := acquireListSlot(context.Background())
		if ok {
			release()
		}
		got <- ok
	}()
	select {
	case <-got:
		t.Fatal("third build did not wait")
	case <-time.After(20 * time.Millisecond):
	}
	first()
	if !<-got {
		t.Fatal("third build failed instead of waiting")
	}
	second()
}
