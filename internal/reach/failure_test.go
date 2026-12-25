package reach

import (
	"errors"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func TestAnAddressNobodyCanUseHasAClearText(t *testing.T) {
	err := errors.New(`Get "agent.test/health": unsupported protocol scheme ""`)
	if got := FailureText(err, "agent.test", i18n.Null); got != "Invalid URL" {
		t.Error(got)
	}
	if got := FailureText(err, "http://agent.test", i18n.Null); got == "Invalid URL" {
		t.Error(got)
	}
}
