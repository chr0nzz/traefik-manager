package agentrole

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/agentcorpus"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const absent = "(nothing)"

var secrets = []string{agentcorpus.MainKey, "made-up:pass", "made-up-token", "made-up-password", "made-up-bouncer-key", "wrong-made-up", "an-extra-key-for-the-corpus"}

const newInV2 = "GET /api/logs/pq"

func TestTheCorpusKnowsTheRoutes(t *testing.T) {
	a := within(t, t.TempDir())
	have := []string{"GET /health"}
	for _, r := range a.routes {
		have = append(have, r.method+" "+r.path)
	}
	want := []string{newInV2}
	for _, r := range agentcorpus.Routes {
		want = append(want, r.Method+" "+r.Path)
	}
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Errorf("the agent has\n%s\nthe corpus\n%s", strings.Join(have, "\n"), strings.Join(want, "\n"))
	}
}

func TestOpenAreasAreStillOpen(t *testing.T) {
	a := within(t, t.TempDir())
	unfinished := map[string]int{}
	for _, r := range a.routes {
		if w := a.ask(r.method, example(r.path), "{}", mainKey); w.Code == 501 {
			unfinished[agentcorpus.AreaOf(r.path)]++
		}
	}
	for _, area := range openAreas {
		if !slices.Contains(agentcorpus.Areas(), area) {
			t.Errorf("no area is called %s", area)
		} else if unfinished[area] == 0 {
			t.Errorf("%s answers on every route now: take it out of openAreas", area)
		}
		delete(unfinished, area)
	}
	for area, n := range unfinished {
		t.Errorf("%s is not in openAreas but %d of its routes answer 501", area, n)
	}
}

func judge(changes map[string]agentcorpus.Change, listed []difference) []string {
	var out []string
	left := maps.Clone(changes)
	for _, d := range listed {
		for part, want := range d.now {
			c, ok := left[part]
			if !ok {
				out = append(out, fmt.Sprintf("%s is like v1 again (%s): take it out of the differences", part, d.why))
				continue
			}
			now := c.Now
			if now == "" {
				now = absent
			}
			if now != want {
				out = append(out, fmt.Sprintf("%s (%s)\n listed: %s\n now:    %s", part, d.why, want, now))
			}
			delete(left, part)
		}
	}
	for _, part := range slices.Sorted(maps.Keys(left)) {
		out = append(out, fmt.Sprintf("%s\n v1:  %s\n now: %s", part, left[part].Was, left[part].Now))
	}
	return out
}

func listedFor(id string) []difference {
	var out []difference
	for _, d := range differences {
		if slices.Contains(d.cases, id) {
			out = append(out, d)
		}
	}
	return out
}

func waiting(c *agentcorpus.Case) string {
	for _, area := range c.Needs() {
		if slices.Contains(openAreas, area) {
			return area
		}
	}
	return ""
}

func TestCorpusOfTheV1Agent(t *testing.T) {
	root, err := agentcorpus.Root()
	if err != nil {
		t.Fatal(err)
	}
	known, err := agentcorpus.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "tma")
	if err := agentcorpus.BuildV2(root, bin); err != nil {
		t.Fatal(err)
	}
	agent := agentcorpus.Agent{Bin: bin, Version: version.App, Waits: true}
	slots := make(chan struct{}, 2*runtime.NumCPU())
	var mu sync.Mutex
	compared, open := 0, map[string]int{}
	t.Cleanup(func() { t.Logf("%d cases compared, waiting for an area: %v", compared, open) })
	for _, c := range agentcorpus.Cases() {
		if area := waiting(c); area != "" {
			open[area]++
			continue
		}
		t.Run(c.ID(), func(t *testing.T) {
			t.Parallel()
			if c.Perms && os.Geteuid() == 0 {
				t.Skip("root reads every file")
			}
			was := known[c.ID()]
			if was == nil {
				t.Fatal("not recorded, run the generator")
			}
			slots <- struct{}{}
			defer func() { <-slots }()
			got, err := agentcorpus.Run(agent, c)
			if err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			compared++
			mu.Unlock()
			for _, problem := range judge(agentcorpus.Compare(was, got.Record), listedFor(c.ID())) {
				t.Error(problem)
			}
			for _, s := range secrets {
				if strings.Contains(got.Log, s) {
					t.Errorf("the log holds %q", s)
				}
			}
		})
	}
}

func TestListedDifferencesNameCasesAndReasons(t *testing.T) {
	ids := map[string]bool{}
	for _, c := range agentcorpus.Cases() {
		ids[c.ID()] = true
	}
	parts := map[string]bool{}
	for _, d := range differences {
		if d.why == "" || len(d.now) == 0 || len(d.cases) == 0 {
			t.Errorf("incomplete: %+v", d)
		}
		for _, id := range d.cases {
			if !ids[id] {
				t.Errorf("no case is called %s", id)
			}
			for part := range d.now {
				if parts[id+" "+part] {
					t.Errorf("%s %s is listed twice", id, part)
				}
				parts[id+" "+part] = true
			}
		}
	}
}

func TestJudgeNoticesEveryKindOfDifference(t *testing.T) {
	listed := []difference{{cases: []string{"x"}, why: "a reason", now: map[string]string{"1.status": "409", "file a": absent}}}
	was := func() map[string]agentcorpus.Change {
		return map[string]agentcorpus.Change{"1.status": {Was: "200", Now: "409"}, "file a": {Was: "0644 x", Now: ""}}
	}
	if got := judge(was(), listed); len(got) != 0 {
		t.Errorf("as listed: %v", got)
	}
	equal := was()
	delete(equal, "1.status")
	if got := judge(equal, listed); len(got) != 1 || !strings.Contains(got[0], "like v1 again") {
		t.Errorf("equal again: %v", got)
	}
	other := was()
	other["1.status"] = agentcorpus.Change{Was: "200", Now: "500"}
	if got := judge(other, listed); len(got) != 1 || !strings.Contains(got[0], "500") {
		t.Errorf("another answer: %v", got)
	}
	more := was()
	more["2.body"] = agentcorpus.Change{Was: "{}", Now: "[]"}
	if got := judge(more, listed); len(got) != 1 || !strings.Contains(got[0], "2.body") {
		t.Errorf("a new difference: %v", got)
	}
}
