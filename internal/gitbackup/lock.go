package gitbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

const (
	lockName  = ".git-push.lock"
	lockPoll  = 25 * time.Millisecond
	readWait  = 3 * time.Second
	resetWait = 3 * time.Minute
)

var ErrBusy = errors.New("another git backup is still running")

func (r *Runner) lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(r.BackupDir, 0o777); err != nil {
		return nil, err
	}
	f, err := fileio.OpenLock(filepath.Join(r.BackupDir, lockName), 0o666)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ErrBusy
		case <-time.After(lockPoll):
		}
	}
}

func (r *Runner) readLock(ctx context.Context) func() {
	ctx, cancel := context.WithTimeout(ctx, readWait)
	defer cancel()
	unlock, err := r.lock(ctx)
	if err != nil {
		return func() {}
	}
	return unlock
}
