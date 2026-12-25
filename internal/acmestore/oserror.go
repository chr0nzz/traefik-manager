package acmestore

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func osText(err error) string {
	var pe *os.PathError
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err.Error()
	}
	msg := errno.Error()
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
	}
	if errors.As(err, &pe) && pe.Op != "read" && pe.Op != "write" && pe.Op != "sync" && pe.Op != "truncate" && pe.Path != "" {
		return fmt.Sprintf("[Errno %d] %s: %s", int(errno), msg, settings.PyRepr(pe.Path))
	}
	return fmt.Sprintf("[Errno %d] %s", int(errno), msg)
}

func OSText(err error) string { return osText(err) }
