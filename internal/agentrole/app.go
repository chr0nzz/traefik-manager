package agentrole

import (
	"context"
	"errors"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

var errNotBuilt = errors.New("not available in this build")

type App struct {
	cfg    *Config
	log    *log.Logger
	events *eventLog
	keys   *keyStore
	routes []route

	requests         *limiter
	wrongKeys        *limiter
	unsignedBodyTime time.Duration
	signedBodyTime   time.Duration
	writeTime        time.Duration

	tasks  tasks
	ctx    context.Context
	cancel context.CancelFunc

	files sync.Mutex

	linksMu sync.Mutex
	links   map[string]string

	configs  configsArea
	static   staticArea
	backups  backupsArea
	raw      rawArea
	traefik  traefikArea
	logs     logsArea
	restart  restartArea
	certs    certsArea
	crowdsec crowdsecArea
	git      gitArea
}

func New(cfg *Config, logger *log.Logger) *App {
	a := &App{
		cfg:              cfg,
		links:            map[string]string{},
		log:              logger,
		events:           newEventLog(),
		requests:         newLimiter(cfg.RateLimit, time.Now),
		wrongKeys:        newLimiter(wrongKeyLimit(cfg.RateLimit), time.Now),
		unsignedBodyTime: unsignedBodyTime,
		signedBodyTime:   signedBodyTime,
		writeTime:        writeTime,
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.keys = openKeys(cfg.BackupDir, a)
	a.configs = newConfigs(a)
	a.static = newStatic(a)
	a.backups = newBackups(a)
	a.raw = newRaw(a)
	a.traefik = newTraefik(a)
	a.logs = newLogs(a)
	a.restart = newRestart(a)
	a.certs = newCerts(a)
	a.crowdsec = newCrowdsec(a)
	a.git = newGit(a)
	a.routes = a.table()
	return a
}

func (a *App) debugf(format string, args ...any) {
	if a.cfg.Debug {
		a.log.Printf("[debug] "+format, args...)
	}
}

func (a *App) ServeHTTP(plain http.ResponseWriter, r *http.Request) {
	w := &timedWriter{plain, a.writeTime}
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		if v == http.ErrAbortHandler {
			panic(v)
		}
		a.log.Printf("%s %q failed: %v\n%s", r.Method, r.URL.Path, v, debug.Stack())
		fail(w, http.StatusInternalServerError, "internal_error", nil, "internal error")
	}()
	limitBody(w, r, a.unsignedBodyTime)
	switch {
	case r.URL.Path == "/health" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		reply(w, map[string]any{"ok": true, "version": version.App})
	case strings.HasPrefix(r.URL.Path, "/api/"):
		a.serveAPI(w, r)
	default:
		notFound(w)
	}
}
