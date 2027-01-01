package launcher

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentsapi"
	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/assets"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/authapi"
	"github.com/chr0nzz/traefik-manager/internal/backupsapi"
	"github.com/chr0nzz/traefik-manager/internal/certsapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/crowdsecapi"
	"github.com/chr0nzz/traefik-manager/internal/dashboard"
	"github.com/chr0nzz/traefik-manager/internal/dashboardapi"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/logsapi"
	"github.com/chr0nzz/traefik-manager/internal/middlewaresapi"
	"github.com/chr0nzz/traefik-manager/internal/monitor"
	"github.com/chr0nzz/traefik-manager/internal/monitorapi"
	"github.com/chr0nzz/traefik-manager/internal/monitorpaths"
	"github.com/chr0nzz/traefik-manager/internal/mwtemplates"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/notifyapi"
	"github.com/chr0nzz/traefik-manager/internal/oidc"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
	"github.com/chr0nzz/traefik-manager/internal/providers"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/settingsapi"
	"github.com/chr0nzz/traefik-manager/internal/setup"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/startup"
	"github.com/chr0nzz/traefik-manager/internal/staticapi"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/toolsapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
)

func secretKey(c *Config) ([]byte, error) {
	return auth.LoadSecretKey(filepath.Dir(SettingsPath(c.AppDir, os.Getenv)), os.Getenv)
}

var waitForPushes = (*backupsapi.API).WaitForPushes

type goParts struct {
	handlers map[string]gate.Handler
	rates    *auth.RateStore
	pushes   func(context.Context) bool
	checks   *checks
	start    *startup.Start
	watch    func(ctx context.Context, g *gate.Gate) (done func(limit time.Duration))
}

func goHandlers(c *Config, logger *log.Logger) goParts {
	path := SettingsPath(c.AppDir, os.Getenv)
	i18n.UseSettingsFile(filepath.Base(path))
	dir := filepath.Dir(path)
	warn, errl := warnLogger(logger), levelLogger(logger, "ERROR")
	fileio.LockWarn.Store(warn)
	cats := i18n.Load(filepath.Join(c.AppDir, "locale"))
	secrets := &auth.Secrets{ConfigDir: dir, Getenv: os.Getenv, Logger: errl}
	store := &settings.Store{Path: path, Env: os.LookupEnv, Secrets: secrets, Catalogs: cats, Info: logger, Warn: warn, Error: errl,
		Watch: &settings.Watch{}}
	history := &notify.Store{Path: settings.OwnFile(path, "notifications"), Settings: store, Catalogs: cats,
		Sender: notify.NewSender(), Info: logger, Warn: warn}
	if err := history.Convert(); err != nil {
		warn.Printf("Could not store %s as JSON: %v", history.Path, err)
	}
	agents := agentstore.Open(path, secrets, logger, warn)
	store.Unmoved = agents.Unmoved
	own := &ownFiles{before: c.sealed, store: store, agents: agents, info: logger, warn: warn, errl: errl, told: func(names []string) {
		history.Add("warning", notify.Translated(&i18n.Spec{
			ID:     "A secret was written to %(files)s in plain text. It has been encrypted in place and is no longer stored in the clear",
			Params: []i18n.Param{{Key: "files", Value: strings.Join(names, ", ")}}}), "security", true)
	}}
	own.prepare()
	api := &authapi.API{
		Settings: store,
		Notify:   history,
		Random:   authapi.CryptoRandom{},
		Reach:    reach.Default(),
	}
	handlers := api.Handlers()
	paths := &settings.Paths{Store: store, AppDir: c.AppDir}
	rule := monitorpaths.New(paths, os.LookupEnv)
	for k, h := range (&settingsapi.API{Settings: store, AppDir: c.AppDir, Reach: api.Reach, Paths: paths}).Handlers() {
		handlers[k] = h
	}
	routesAPI := &routesapi.API{Settings: store, Paths: paths, Reach: api.Reach, Lookup: os.LookupEnv, AppDir: c.AppDir, Notify: api.Notify, Agents: agents}
	for k, h := range routesAPI.Handlers() {
		handlers[k] = h
	}
	page := &pages.Pages{Random: api.Random, AssetVersion: pages.AssetVersion(c.AppDir)}
	for k, h := range (&pages.API{Pages: page, Routes: routesAPI}).Handlers() {
		handlers[k] = h
	}
	sessions := &signin.Sessions{Settings: store, Notify: history}
	failures := &ratelimit.Failures{}
	for k, h := range (&signin.API{Sessions: sessions, Pages: page, Random: api.Random, Failures: failures}).Handlers() {
		handlers[k] = h
	}
	for k, h := range (&oidc.API{Sessions: sessions, Random: api.Random, Reach: api.Reach}).Handlers() {
		handlers[k] = h
	}
	for k, h := range (&toolsapi.API{AppDir: c.AppDir}).Handlers() {
		handlers[k] = h
	}
	for k, h := range (&assets.API{AppDir: c.AppDir}).Handlers() {
		handlers[k] = h
	}
	groups := dashboard.Config{Path: dashboardapi.ConfigPath(path), Info: logger, Error: errl}
	if err := groups.Convert(); err != nil {
		warn.Printf("Could not store %s as JSON: %v", groups.Path, err)
	}
	dash := &dashboardapi.API{Settings: store, Paths: paths, Reach: api.Reach, Lookup: os.LookupEnv, AppDir: c.AppDir, AgentProblem: routesAPI.AgentProblem}
	for k, h := range dash.Handlers() {
		handlers[k] = h
	}
	templates := mwtemplates.Store{Path: mwtemplates.Path(path), Info: logger}
	if err := templates.Convert(); err != nil {
		warn.Printf("Could not store %s as JSON: %v", templates.Path, err)
	}
	backups := &backupsapi.API{Settings: store, Paths: paths, Reach: api.Reach, Lookup: os.LookupEnv, AppDir: c.AppDir, Notify: api.Notify, Agents: routesAPI, Way: routesAPI.KeptWay}
	backups.Git = backups.NewRunner(nil)
	routesAPI.Pushed = func(agentID, action string) {
		if agentID == "" {
			backups.AutoPush(action)
			return
		}
		backups.AutoPushAgent(agentID, action)
	}
	for k, h := range backups.Handlers() {
		handlers[k] = h
	}
	for k, h := range (&notifyapi.API{Settings: store, Notify: history, Random: authapi.CryptoRandom{}}).Handlers() {
		handlers[k] = h
	}
	rates := &auth.RateStore{ConfigDir: dir, Logger: warn}
	control := &traefikctl.Control{Lookup: os.LookupEnv, AppDir: c.AppDir}
	limits := traefikctl.NewLimits(rates, os.LookupEnv)
	self := &traefikctl.Control{Lookup: os.LookupEnv, AppDir: c.AppDir, Mounts: traefikctl.ProcMounts}
	for k, h := range (&setup.API{Sessions: sessions, Pages: page, Random: api.Random, Failures: failures, Routes: routesAPI,
		Docker: self, Reach: api.Reach, Git: backups.Git}).Handlers() {
		handlers[k] = h
	}
	for k, h := range (&middlewaresapi.API{Settings: store, Paths: paths, Reach: api.Reach}).Handlers() {
		handlers[k] = h
	}
	for k, h := range (&staticapi.API{Settings: store, Paths: paths, Reach: api.Reach, Control: control, Limits: limits, Notify: api.Notify,
		Routes: routesAPI, Backups: backups}).Handlers() {
		handlers[k] = h
	}
	storage := &monitor.Storage{Paths: paths, Lookup: os.LookupEnv}
	configs := func() (configpaths.List, bool) { return configpaths.Current(routesAPI.ConfigEnv()) }
	for k, h := range (&monitorapi.API{Storage: storage, Configs: configs, Started: func() bool { return c.started == nil || c.started.Load() }}).Handlers() {
		handlers[k] = h
	}
	lapi := &crowdsec.Client{Reach: api.Reach, Store: crowdsec.Files{Dir: dir}}
	for k, h := range (&crowdsecapi.API{Settings: store, Client: lapi, Notify: api.Notify}).Handlers() {
		handlers[k] = h
	}
	logs := &logsapi.API{Settings: store, Paths: paths, Configs: rule.Configs, Notify: api.Notify, Reach: api.Reach, Traefik: routesAPI.HostTraefik}
	for k, h := range logs.Handlers() {
		handlers[k] = h
	}
	agentsAPI := &agentsapi.API{Settings: store, Agents: agents, Reach: api.Reach, Random: api.Random, Confirm: api, Limits: limits,
		Paths:    configpaths.Env{Lookup: os.LookupEnv, AppDir: c.AppDir},
		AutoPush: backups.AutoPushAgent, Way: routesAPI.KeptWay, NoteKept: routesAPI.NoteKept, StaticWarnings: staticedit.Warnings,
		RemoveClone: func(ctx context.Context, id string) error { return backups.Git.Reset(ctx, gitbackup.AgentRepo(id)) }}
	routesAPI.LogLines = logs.LastLines
	routesAPI.PqCount = func(c *gate.Call, server string) []byte {
		if server == "" {
			return logs.PqCount(c)
		}
		return agentsAPI.PqCount(c, server)
	}
	days := &dayCounts{store: &pqlog.Store{Path: filepath.Join(dir, pqlog.StoreName), Info: logger}, host: logs.DayCounts, agent: agentsAPI.DayCounts, agents: agents, warn: warn}
	routesAPI.Days = days.store
	certs := &certsapi.API{Settings: store, Paths: paths, Routes: routesAPI, Control: control, Limits: limits, Notify: api.Notify, AgentUsage: agentsAPI.CertUsage}
	backups.Control, backups.Limits, backups.Certs = control, limits, certs.BackupStores
	for k, h := range certs.Handlers() {
		handlers[k] = h
	}
	for k, h := range agentsAPI.Handlers() {
		handlers[k] = h
	}
	list := &monitor.Checks{Settings: store, Agents: agents, Reach: api.Reach, Getenv: os.Getenv, Storage: storage, Configs: configs,
		GeoIP: logs.GeoIP(), Notify: history, Releases: dash.Releases(), LAPI: lapi, Dashboard: groups,
		Tabs: &providers.Tabs{Settings: store, Agents: agents}, Info: logger, Warn: warn, Error: errl}
	parts := goParts{handlers: handlers, rates: rates, pushes: func(ctx context.Context) bool { return waitForPushes(backups, ctx) },
		checks: newChecks(dir, list, own.prepare, logger, warn, errl)}
	parts.watch = func(ctx context.Context, g *gate.Gate) func(time.Duration) {
		over := make(chan struct{})
		go days.run(ctx, g)
		go agentsAPI.WatchLinks(ctx, func(level string, note *i18n.Spec) { history.Add(level, notify.Translated(note), "agent", true) }, logger)
		go func() {
			defer close(over)
			routesAPI.WatchPQ(ctx, g)
		}()
		return func(limit time.Duration) {
			select {
			case <-over:
			case <-time.After(limit):
			}
		}
	}
	parts.start = &startup.Start{Settings: store, Paths: paths, Storage: storage, Configs: configs, Lookup: os.LookupEnv,
		Info: logger, Warn: warn, Error: errl}
	return parts
}

func finishPushes(c *Config, wait func(context.Context) bool, logger *log.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), c.GracefulAfter)
	defer cancel()
	if !wait(ctx) {
		logger.Printf("Stopping while a git backup is still running, the next change pushes again")
	}
}

func workIn(c *Config) error {
	dir, err := filepath.Abs(c.AppDir)
	if err != nil {
		return err
	}
	c.AppDir = dir
	return os.Chdir(dir)
}

const headerTime = 30 * time.Second

var requestTime = 2 * headerTime

func newServer(handler http.Handler, logger *log.Logger) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: headerTime, ReadTimeout: requestTime, IdleTimeout: 120 * time.Second, ErrorLog: logger}
}

func Run(c *Config, logger *log.Logger) int {
	errl := levelLogger(logger, "ERROR")
	if c.Role == RoleAgent {
		errl.Printf("TM_ROLE=agent is not available in this build yet. Run the traefik-manager-agent image for agents.")
		return 2
	}
	if err := workIn(c); err != nil {
		errl.Printf("Cannot use the program folder %s: %v", c.AppDir, err)
		return 1
	}
	if names := WithoutEffect(os.Environ()); len(names) > 0 {
		logger.Printf("Set and without effect since version 2: %s", strings.Join(names, ", "))
	}
	var secure *tlsFiles
	if c.TLS.Cert != "" {
		var err error
		if secure, err = openTLS(c.TLS, logger, warnLogger(logger)); err != nil {
			errl.Printf("HTTPS from the start command: %v", err)
			return 1
		}
	}
	trustedDefault := DecideTrustedDefault(SettingsPath(c.AppDir, os.Getenv), logger)
	key, err := secretKey(c)
	if err != nil {
		errl.Printf("%v", err)
		return 1
	}
	c.sealed = moveOwnFiles(c, logger)
	applyLabels(context.Background(), &traefikctl.Control{Lookup: os.LookupEnv, AppDir: c.AppDir}, logger)
	c.started = new(atomic.Bool)
	parts := goHandlers(c, logger)
	handler, err := gate.New(gate.Config{AppDir: c.AppDir, SecretKey: key, Getenv: os.Getenv, Info: logger,
		Warn: warnLogger(logger), Error: errl,
		Handlers: parts.handlers, Rates: parts.rates, TrustedDefault: trustedDefault, Watch: parts.start.Settings.Watch})
	if err != nil {
		errl.Printf("%v", err)
		return 1
	}
	ln, err := listen(c.Network, c.Address)
	if err != nil {
		errl.Printf("Cannot listen on %s: %v", c.Address, err)
		return 1
	}
	parts.start.SecretKey, parts.start.TrustedDefault = key, trustedDefault
	if err := parts.start.Run(); err != nil {
		ln.Close()
		if c.Network == "unix" {
			removeSocket(c.Address)
		}
		errl.Printf("%v", err)
		return 1
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	parts.checks.owner.Take()
	defer parts.checks.stop(c.GracefulAfter)
	srv := newServer(handler, logger)
	if secure != nil {
		ln = secure.listen(ln)
		srv.ErrorLog = log.New(withoutHealthChecks{logger.Writer()}, "", 0)
	}
	running, ended := context.WithCancel(context.Background())
	defer ended()
	if os.Getpid() == 1 {
		go reapStrays(running)
	}
	if c.TestMonitor == "once" {
		parts.checks.once(running)
	}
	c.started.Store(true)
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	logger.Printf("Listening on %s", c.Address)
	if secure != nil {
		logger.Printf("Serving HTTPS with %s from the start command", c.TLS.Cert)
	}
	logger.Print(startup.UpAndReady)
	if err := notifyReady(os.Getenv("NOTIFY_SOCKET")); err != nil {
		warnLogger(logger).Printf("Could not tell systemd that the start is done: %v", err)
	}
	if c.TestMonitor == "" {
		parts.checks.start()
	}
	watching, unwatch := context.WithCancel(context.Background())
	defer unwatch()
	watched := parts.watch(watching, handler)

	code := 0
wait:
	for {
		select {
		case sig := <-signals:
			if sig == syscall.SIGHUP {
				logger.Printf("Received %s: nothing to reload, settings and config files are read again with every request", sig)
				continue
			}
			logger.Printf("Received %s, shutting down", sig)
			break wait
		case err := <-served:
			errl.Printf("Server stopped: %v", err)
			code = 1
			break wait
		}
	}
	ended()
	unwatch()
	parts.checks.cancel()
	shutdownCtx, done := context.WithTimeout(context.Background(), c.GracefulAfter)
	srv.Shutdown(shutdownCtx)
	done()
	watched(c.GracefulAfter)
	finishPushes(c, parts.pushes, logger)
	if c.Network == "unix" {
		removeSocket(c.Address)
	}
	return code
}
