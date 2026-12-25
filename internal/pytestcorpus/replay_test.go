package pytestcorpus

import (
	"context"
	"encoding/hex"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentsapi"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/authapi"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/certsapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/crowdsecapi"
	"github.com/chr0nzz/traefik-manager/internal/dashboardapi"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/logsapi"
	"github.com/chr0nzz/traefik-manager/internal/middlewaresapi"
	"github.com/chr0nzz/traefik-manager/internal/monitor"
	"github.com/chr0nzz/traefik-manager/internal/monitorapi"
	"github.com/chr0nzz/traefik-manager/internal/monitorpaths"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/notifyapi"
	"github.com/chr0nzz/traefik-manager/internal/oidc"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/settingsapi"
	"github.com/chr0nzz/traefik-manager/internal/setup"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/staticapi"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/toolsapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

type notThere struct{ http.RoundTripper }

func (n notThere) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := n.RoundTripper.RoundTrip(r)
	if err == nil {
		res.StatusCode = http.StatusNotFound
	}
	return res, err
}

func still() float64 { return 1000 }

func versionFour(h string) string {
	b, _ := hex.DecodeString(h)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func everything(d viewtest.Deps) map[string]gate.Handler {
	paths := &settings.Paths{Store: d.Settings, AppDir: d.Dir}
	monitorpaths.New(paths, d.Lookup)
	configs := configpaths.Env{Lookup: d.Lookup, AppDir: d.Dir}
	agents := agentstore.Open(d.Settings.Path, d.Settings.Secrets, d.Settings.Info, d.Settings.Warn)
	limits := traefikctl.NewLimits(&auth.RateStore{ConfigDir: d.Dir, Now: d.Now}, d.Lookup)
	control := &traefikctl.Control{Lookup: d.Lookup, AppDir: d.Dir}
	page, failures := &pages.Pages{Random: d.Random}, &ratelimit.Failures{Lookup: d.Lookup}
	sessions := &signin.Sessions{Settings: d.Settings, Notify: d.Notify}
	d.Notify.Sender = &notify.Sender{Client: &http.Client{Transport: notThere{d.Outbound}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	account := &authapi.API{Settings: d.Settings, Notify: d.Notify, Random: d.Random, Lookup: d.Lookup, Reach: d.Reach}
	routes := &routesapi.API{Settings: d.Settings, Paths: paths, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now, Pushed: d.Pushed, PingClock: still}
	backups := &backupsapi.API{Settings: d.Settings, Paths: paths, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Agents: routes, Now: d.Now}
	remote := &agentsapi.API{Settings: d.Settings, Reach: d.Reach, Random: d.Random, Agents: agents, Confirm: account, Paths: configs, Limits: limits, AutoPush: d.Pushed, StaticWarnings: staticedit.Warnings,
		RemoveClone: func(context.Context, string) error { return nil }}
	certs := &certsapi.API{Settings: d.Settings, Paths: paths, Notify: d.Notify, Now: d.Now, AgentUsage: remote.CertUsage, Routes: routes, Control: control, Limits: limits}
	backups.Control, backups.Limits, backups.Certs = control, limits, certs.BackupStores
	out := map[string]gate.Handler{}
	for _, part := range []map[string]gate.Handler{
		account.Handlers(), routes.Handlers(), backups.Handlers(), remote.Handlers(),
		(&settingsapi.API{Settings: d.Settings, AppDir: d.Dir, Reach: d.Reach, Paths: paths}).Handlers(),
		certs.Handlers(),
		(&crowdsecapi.API{Settings: d.Settings, Notify: d.Notify, Client: &crowdsec.Client{Reach: d.Reach, Store: crowdsec.Files{Dir: d.Dir}, Now: d.Now}}).Handlers(),
		(&dashboardapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Now: d.Now, PingClock: still, AgentProblem: routes.AgentProblem}).Handlers(),
		(&logsapi.API{Settings: d.Settings, Paths: paths, Configs: configs, Notify: d.Notify, Reach: d.Reach, Now: d.Now}).Handlers(),
		(&middlewaresapi.API{Settings: d.Settings, Paths: paths, Reach: d.Reach, Now: d.Now, NewID: func() string { return versionFour(d.Random.TokenHex(16)) }}).Handlers(),
		(&monitorapi.API{Storage: &monitor.Storage{Paths: paths, Lookup: d.Lookup, Pid: os.Getpid()},
			Configs: func() (configpaths.List, bool) { return configpaths.Current(configs) }}).Handlers(),
		(&notifyapi.API{Settings: d.Settings, Notify: d.Notify, Random: d.Random, Now: d.Now}).Handlers(),
		(&oidc.API{Sessions: sessions, Random: d.Random, Reach: d.Reach}).Handlers(),
		(&signin.API{Sessions: sessions, Pages: page, Random: d.Random, Failures: failures}).Handlers(),
		(&setup.API{Sessions: sessions, Pages: page, Random: d.Random, Failures: failures, Routes: routes, Docker: control, Reach: d.Reach}).Handlers(),
		(&staticapi.API{Settings: d.Settings, Paths: paths, Reach: d.Reach, Notify: d.Notify, Routes: routes, Backups: backups, Control: control, Limits: limits}).Handlers(),
		(&toolsapi.API{AppDir: d.Dir, Random: d.Random, Now: d.Now}).Handlers(),
	} {
		maps.Copy(out, part)
	}
	return out
}

func TestTheRequestsOfThePytestSuiteAnswerLikeV1(t *testing.T) {
	viewtest.RunEdits(t, filepath.Join("testdata", "views.json.gz"), everything)
}
