package certsapi

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentsapi"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

type scripted struct{ to *reach.Client }

func (s scripted) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := s.to.Send(r.Context(), &reach.Request{Method: r.Method, URL: r.URL.String()})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: resp.Status, Header: resp.Header, Body: io.NopCloser(bytes.NewReader(resp.Body)), Request: r}, nil
}

func fromDeps(d viewtest.Deps) *API {
	agents := &agentsapi.API{Settings: d.Settings, Reach: d.Reach, Paths: configpaths.Env{Lookup: d.Lookup, AppDir: d.Dir},
		Agents: agentstore.Open(d.Settings.Path, d.Settings.Secrets, d.Settings.Info, d.Settings.Warn)}
	return &API{Settings: d.Settings, Paths: &settings.Paths{Store: d.Settings, AppDir: d.Dir}, Notify: d.Notify, Now: d.Now, AgentUsage: agents.CertUsage,
		Routes:  &routesapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now},
		Control: &traefikctl.Control{Lookup: d.Lookup, AppDir: d.Dir, Transport: scripted{d.Reach}},
		Limits:  traefikctl.NewLimits(&auth.RateStore{ConfigDir: d.Dir, Now: d.Now}, d.Lookup)}
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		a := fromDeps(d)
		handlers := a.Handlers()
		for _, name := range []string{"api_certs", "api_certs_usage"} {
			handlers[name] = refusedLikeV1(a, handlers[name].(view))
		}
		return handlers
	})
}

func refusedLikeV1(a *API, read view) view {
	return func(c *gate.Call) (gate.Reply, bool) {
		if serverArg(c) != "" {
			return read(c)
		}
		if files, release, ok := a.Routes.ConfigFiles(c); ok {
			r, broken := routesapi.Unusable(c, files.Parsed)
			release()
			if broken {
				return r, true
			}
		}
		return read(c)
	}
}
