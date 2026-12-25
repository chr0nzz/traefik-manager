package launcher

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/monitor"
)

type checks struct {
	list   *monitor.Checks
	owner  *monitor.Owner
	info   *log.Logger
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

func newChecks(dir string, list *monitor.Checks, prepared func() bool, info, warn, errl *log.Logger) *checks {
	k := &checks{list: list, info: info}
	k.ctx, k.cancel = context.WithCancel(context.Background())
	k.owner = &monitor.Owner{Dir: dir, Info: info, Warn: warn, Monitor: &monitor.Monitor{
		File:   &monitor.File{Path: filepath.Join(dir, "monitor.json"), Info: info, Warn: warn},
		Checks: list.List(),
		Ready:  func() bool { return prepared() && list.Ready() },
		Raise:  func(a monitor.Alert) { list.Notify.Add(a.Type, a.Message, a.Category, true) },
		Warn:   warn,
		Error:  errl,
	}}
	return k
}

func (k *checks) once(ctx context.Context) {
	k.owner.Once(ctx)
}

func (k *checks) start() {
	if k.done != nil {
		return
	}
	k.done = make(chan struct{})
	go func() {
		defer close(k.done)
		k.owner.Run(k.ctx)
	}()
}

func (k *checks) stop(limit time.Duration) {
	k.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if k.done != nil {
		select {
		case <-k.done:
		case <-ctx.Done():
			k.info.Printf("Stopping while a background check is still running, it runs again at the next start")
			return
		}
	}
	if !k.list.Notify.WaitSent(ctx) {
		k.info.Printf("Stopping while a notification is still being sent")
	}
	k.owner.Release()
}
