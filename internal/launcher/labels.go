package launcher

import (
	"context"
	"log"
	"os"
	"sort"

	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

func applyLabels(ctx context.Context, ctl *traefikctl.Control, logger *log.Logger) {
	values := ctl.ReadLabels(ctx, logger, warnLogger(logger))
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := os.Setenv(name, values[name]); err != nil {
			warnLogger(logger).Printf("Cannot use the traefik-manager label value for %s", name)
		}
	}
	go ctl.WarnIfProxyTooOpen(ctx, warnLogger(logger))
}
