package childproc

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

var (
	mu    sync.Mutex
	owned = map[int]bool{}
)

func Start(cmd *exec.Cmd) (wait func() error, err error) {
	mu.Lock()
	defer mu.Unlock()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pid := cmd.Process.Pid
	owned[pid] = true
	return func() error {
		err := cmd.Wait()
		mu.Lock()
		delete(owned, pid)
		mu.Unlock()
		return err
	}, nil
}

func Run(cmd *exec.Cmd) error {
	wait, err := Start(cmd)
	if err != nil {
		return err
	}
	return wait()
}

func Strays(reap func(pid int)) bool {
	pids, ok := zombies("/proc", os.Getpid())
	if !ok {
		return false
	}
	for _, pid := range pids {
		mu.Lock()
		if !owned[pid] {
			reap(pid)
		}
		mu.Unlock()
	}
	return true
}

func zombies(proc string, parent int) ([]int, bool) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, false
	}
	var out []int
	numeric := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		numeric = true
		raw, err := os.ReadFile(proc + "/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(raw)
		f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(f) > 1 && f[0] == "Z" && f[1] == strconv.Itoa(parent) {
			out = append(out, pid)
		}
	}
	return out, numeric
}
