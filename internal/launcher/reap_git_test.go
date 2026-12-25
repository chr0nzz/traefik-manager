package launcher

import (
	"context"
	"errors"
	"os/exec"
	"sync"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/childproc"
)

func TestReaperLeavesOwnedChildrenToTheirCaller(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { reapStrays(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	var wg sync.WaitGroup
	errs := make(chan error, 400)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 40; j++ {
				err := childproc.Run(exec.Command("sh", "-c", "exit 3"))
				var ee *exec.ExitError
				if !errors.As(err, &ee) || ee.ExitCode() != 3 {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	n := 0
	for err := range errs {
		if n == 0 {
			t.Errorf("a command lost its exit status: %v", err)
		}
		n++
	}
	cancel()
	<-done
}
