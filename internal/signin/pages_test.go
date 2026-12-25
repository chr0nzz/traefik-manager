package signin

import (
	"os"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pagecorpus"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func handlers(p *pages.Pages, version string) func(viewtest.Deps) map[string]gate.Handler {
	return func(d viewtest.Deps) map[string]gate.Handler {
		p.Random, p.AssetVersion = d.Random, version
		return (&API{Sessions: &Sessions{Settings: d.Settings, Notify: d.Notify}, Pages: p, Random: d.Random,
			Failures: &ratelimit.Failures{Lookup: d.Lookup}}).Handlers()
	}
}

func TestPagesLikeV1(t *testing.T) {
	p := &pages.Pages{}
	pagecorpus.Run(t, pagecorpus.Endpoints("login", "login_otp", "force_change_password", "logout"),
		func(d pagecorpus.Deps) map[string]gate.Handler { return handlers(p, d.AssetVersion)(d.Deps) })
}
