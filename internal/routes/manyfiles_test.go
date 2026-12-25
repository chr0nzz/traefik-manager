package routes

import (
	"fmt"
	"runtime"
	"testing"
)

func buildBytes(t *testing.T, n int) uint64 {
	t.Helper()
	files := make([]*Parsed, n)
	for i := range files {
		src := fmt.Sprintf("http:\n  routers:\n    r%d: {rule: \"Host(`r%d`)\", service: s%d}\n  services:\n    s%d: {loadBalancer: {servers: [{url: \"http://a:%d\"}]}}\n", i, i, i, i, i)
		p, err := ParseText(fmt.Sprintf("/c/f%d.yml", i), src)
		if err != nil {
			t.Fatal(err)
		}
		files[i] = p
	}
	in := &Input{Files: files, DirSet: true, DisabledRoutes: NewDict(), Ledger: NewDict(), EntryPointMW: func() *Dict { return NewDict() },
		Fetch: func(string) (any, error) { return nil, nil }, LiveTLS: true}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	out, why, err := Build(in)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("%s %v", why, err)
	}
	if len(out.Apps) != n {
		t.Fatalf("apps %d", len(out.Apps))
	}
	return after.TotalAlloc - before.TotalAlloc
}

func TestBuildManyFilesAllocatesLinearly(t *testing.T) {
	small, big := buildBytes(t, 250), buildBytes(t, 2000)
	if big > 12*small {
		t.Fatalf("8x files: %d then %d bytes", small, big)
	}
}
