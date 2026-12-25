package fileio

import (
	"context"
	"errors"
	"time"
)

var (
	ErrBusy   = errors.New("fileio: the edit lock is held by another change")
	ErrNoLock = errors.New("fileio: the edit lock file cannot be used")
)

const longestQueue = 10

type lockTurn struct {
	unlock func()
	err    error
}

func EditLockWithin(ctx context.Context, settingsPath, scope string, wait time.Duration) (func(), error) {
	path := editLockPath(settingsPath, scope)
	f, err := openLock(path)
	if err != nil {
		tellLock(path, err)
		return nil, ErrNoLock
	}
	f.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	turn := make(chan lockTurn)
	go func() {
		unlock, ok := StrictLock(path)
		got := lockTurn{unlock: unlock}
		if !ok {
			got.err = ErrNoLock
		}
		select {
		case turn <- got:
		case <-ctx.Done():
			if ok {
				unlock()
			}
		}
	}()
	still := time.NewTicker(wait)
	defer still.Stop()
	seen := turnsOf(path)
	for range longestQueue {
		select {
		case got := <-turn:
			return got.unlock, got.err
		case <-ctx.Done():
			return nil, ErrBusy
		case <-still.C:
		}
		now := turnsOf(path)
		if now == seen {
			break
		}
		seen = now
	}
	return nil, ErrBusy
}
