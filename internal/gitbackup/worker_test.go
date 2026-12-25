package gitbackup

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestWorkerRunsOneAndKeepsOneWaiting(t *testing.T) {
	var w Worker
	var mu sync.Mutex
	var jobs []Job
	running, most := 0, 0
	gate := make(chan struct{})
	run := func(j Job) Outcome {
		mu.Lock()
		jobs = append(jobs, j)
		running++
		most = max(most, running)
		mu.Unlock()
		<-gate
		mu.Lock()
		running--
		mu.Unlock()
		return Outcome{Changed: true}
	}
	first := w.Push("a", Job{Action: "one"}, run)
	var rest []*Ticket
	for i := 0; i < 50; i++ {
		rest = append(rest, w.Push("a", Job{Action: "more"}, run))
	}
	manual := w.Push("a", Job{Action: "manual", Message: "mine", Manual: true}, run)
	w.Push("a", Job{Action: "manual", Message: "second", Manual: true}, run)
	w.Push("a", Job{Action: "late"}, run)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	gate <- struct{}{}
	if out := first.Wait(ctx); !out.Changed {
		t.Errorf("%+v", out)
	}
	gate <- struct{}{}
	for _, k := range append(rest, manual) {
		if out := k.Wait(ctx); !out.Changed {
			t.Errorf("%+v", out)
		}
	}
	if !w.Wait(ctx) {
		t.Fatal("not idle")
	}
	if len(jobs) != 2 || most != 1 || jobs[0].Action != "one" || jobs[1].Message != "mine" {
		t.Errorf("most %d jobs %+v", most, jobs)
	}
}

func TestWorkerReposAreIndependentAndSurviveTheRequest(t *testing.T) {
	var w Worker
	gate := make(chan struct{})
	ran := make(chan string, 2)
	slow := w.Push("a", Job{}, func(Job) Outcome { <-gate; ran <- "a"; return Outcome{} })
	if out := w.Push("b", Job{}, func(Job) Outcome { ran <- "b"; return Outcome{} }).Wait(context.Background()); out.Err != nil {
		t.Fatal(out.Err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out := slow.Wait(ctx); !errors.Is(out.Err, ErrStopped) {
		t.Errorf("%+v", out)
	}
	if w.Wait(ctx) {
		t.Error("idle while a push runs")
	}
	close(gate)
	if !w.Wait(context.Background()) || len(ran) != 2 {
		t.Error("the push did not outlive the request")
	}
}

func TestWorkerSurvivesAPanic(t *testing.T) {
	var w Worker
	if out := w.Push("a", Job{}, func(Job) Outcome { panic("x") }).Wait(context.Background()); out.Err == nil {
		t.Error("no error")
	}
	if out := w.Push("a", Job{}, func(Job) Outcome { return Outcome{Changed: true} }).Wait(context.Background()); !out.Changed {
		t.Error("stuck")
	}
}
