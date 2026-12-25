package gitbackup

import (
	"context"
	"errors"
	"sync"
)

type Job struct {
	Action  string
	Message string
	Manual  bool
}

type Outcome struct {
	Changed bool
	Err     error
	Note    any
}

type task struct {
	job  Job
	done chan struct{}
	out  Outcome
}

type queue struct {
	running *task
	waiting *task
}

type Worker struct {
	mu     sync.Mutex
	repos  map[string]*queue
	active sync.WaitGroup
}

type Ticket struct{ t *task }

var ErrStopped = errors.New("the request ended before the push did")

func (w *Worker) Push(repo string, job Job, run func(Job) Outcome) *Ticket {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.repos == nil {
		w.repos = map[string]*queue{}
	}
	q := w.repos[repo]
	if q == nil {
		q = &queue{running: &task{job: job, done: make(chan struct{})}}
		w.repos[repo] = q
		w.active.Add(1)
		go w.work(repo, q, run)
		return &Ticket{q.running}
	}
	if q.waiting == nil {
		q.waiting = &task{job: job, done: make(chan struct{})}
	} else if job.Manual && !q.waiting.job.Manual {
		q.waiting.job = job
	}
	return &Ticket{q.waiting}
}

func (w *Worker) work(repo string, q *queue, run func(Job) Outcome) {
	defer w.active.Done()
	for {
		t := q.running
		t.out = guarded(t.job, run)
		close(t.done)
		w.mu.Lock()
		if q.waiting == nil {
			delete(w.repos, repo)
			w.mu.Unlock()
			return
		}
		q.running, q.waiting = q.waiting, nil
		w.mu.Unlock()
	}
}

func guarded(job Job, run func(Job) Outcome) (out Outcome) {
	defer func() {
		if p := recover(); p != nil {
			out = Outcome{Err: &Failure{Step: StepPush, Detail: "internal error"}}
		}
	}()
	return run(job)
}

func (t *Ticket) Wait(ctx context.Context) Outcome {
	select {
	case <-t.t.done:
		return t.t.out
	case <-ctx.Done():
		return Outcome{Err: ErrStopped}
	}
}

func (w *Worker) Wait(ctx context.Context) bool {
	idle := make(chan struct{})
	go func() {
		w.active.Wait()
		close(idle)
	}()
	select {
	case <-idle:
		return true
	case <-ctx.Done():
		return false
	}
}
