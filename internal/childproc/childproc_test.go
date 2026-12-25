package childproc

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestStraysLeavesOwnedChildren(t *testing.T) {
	wait, err := Start(exec.Command("sh", "-c", "exit 3"))
	if err != nil {
		t.Fatal(err)
	}
	stray := exec.Command("sh", "-c", "exit 0")
	if err := stray.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	reaped := map[int]bool{}
	if !Strays(func(pid int) {
		if got, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil); err == nil && got == pid {
			reaped[pid] = true
		}
	}) {
		t.Skip("no /proc")
	}
	var ee *exec.ExitError
	if err := wait(); !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Errorf("the owned child lost its status: %v", err)
	}
	if len(reaped) != 1 || !reaped[stray.Process.Pid] {
		t.Errorf("reaped %v, want only %d", reaped, stray.Process.Pid)
	}
	if len(owned) != 0 {
		t.Errorf("still owned: %v", owned)
	}
}
