package launcher

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/childproc"
)

func reapStrays(ctx context.Context) {
	sigs := make(chan os.Signal, 16)
	signal.Notify(sigs, syscall.SIGCHLD)
	defer signal.Stop(sigs)
	for {
		childproc.Strays(func(p int) {
			var ws syscall.WaitStatus
			syscall.Wait4(p, &ws, syscall.WNOHANG, nil)
		})
		select {
		case <-ctx.Done():
			return
		case <-sigs:
		}
	}
}
