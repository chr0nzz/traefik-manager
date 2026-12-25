package staticapi

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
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
	routes := &routesapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now}
	backups := &backupsapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Agents: routes, Now: d.Now}
	return &API{Settings: d.Settings, Paths: &settings.Paths{Store: d.Settings, AppDir: d.Dir}, Reach: d.Reach, Notify: d.Notify, Routes: routes, Backups: backups,
		Control: &traefikctl.Control{Lookup: d.Lookup, AppDir: d.Dir, Transport: scripted{d.Reach}},
		Limits:  traefikctl.NewLimits(&auth.RateStore{ConfigDir: d.Dir, Now: d.Now}, d.Lookup)}
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return fromDeps(d).Handlers()
	})
}

func TestConfigViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "config.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return fromDeps(d).Handlers()
	})
}

func TestInstallViewsMatchV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views-install.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return fromDeps(d).Handlers()
	})
}

func TestAStaticFileNobodyCanReadIsNamedWithTheReason(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct{ text, want string }{
		"latin.yml":  {"a: \xe9\n", "the file is not UTF-8 text"},
		"broken.yml": {"a: 1\nb: [\n", "line 3: "},
		"large.yml":  {"#" + strings.Repeat("x", maxFile), staticedit.TooLarge},
		"twice.yml":  {"a: 1\na: 2\n", `line 2: the key "a" is given twice`},
		"good.yml":   {"a: !!str 1\n", ""},
	} {
		path := filepath.Join(dir, name)
		os.WriteFile(path, []byte(c.text), 0o600)
		raw, got := readShown(path)
		if got == "" {
			if _, err := staticedit.Shown(staticedit.NewBudget(), raw); err != nil {
				got = err.Error()
			}
		}
		if !strings.HasPrefix(got, c.want) || (got == "") != (c.want == "") {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
