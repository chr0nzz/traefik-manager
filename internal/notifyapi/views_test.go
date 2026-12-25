package notifyapi

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		d.Notify.Sender = &notify.Sender{Client: &http.Client{Transport: d.Outbound, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
		return (&API{Settings: d.Settings, Notify: d.Notify, Random: d.Random, Now: d.Now}).Handlers()
	})
}
