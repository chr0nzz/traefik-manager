package monitor

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const LockName = ".monitor.lock"

type Owner struct {
	Dir     string
	Monitor *Monitor
	Info    *log.Logger
	Warn    *log.Logger
	Every   time.Duration

	held *os.File
	told string
}

func (o *Owner) say(to *log.Logger, text string) {
	if o.told != text && to != nil {
		to.Print(text)
	}
	o.told = text
}

func (o *Owner) Take() bool {
	if o.held != nil {
		return true
	}
	path := filepath.Join(o.Dir, LockName)
	f, err := fileio.OpenLock(path, 0o666)
	if err != nil {
		o.say(o.Warn, "The background checks do not run, "+path+" cannot be used: "+err.Error())
		return false
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	switch {
	case err == nil:
		o.held = f
		o.say(o.Info, "Background checks started")
		return true
	case errors.Is(err, syscall.EWOULDBLOCK):
		o.say(o.Info, "Another Traefik Manager on this folder runs the background checks, this one takes over when it stops")
	default:
		o.say(o.Warn, "The background checks do not run, "+path+" cannot be locked: "+err.Error())
	}
	f.Close()
	return false
}

func (o *Owner) Release() {
	if o.held != nil {
		o.held.Close()
		o.held = nil
	}
}

func (o *Owner) Once(ctx context.Context) bool {
	if !o.Take() {
		return false
	}
	o.Monitor.RunOnce(ctx, true)
	return true
}

func (o *Owner) Run(ctx context.Context) {
	every := o.Every
	if every <= 0 {
		every = Tick
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for ctx.Err() == nil {
		if o.Take() {
			o.Monitor.RunOnce(ctx, false)
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}
