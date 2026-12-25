package agentrole

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	restartWindow = time.Minute
	restartWait   = 400 * time.Millisecond
	dockerTime    = 60 * time.Second
	proxyTime     = 3 * time.Second
	proxyKept     = 5 * time.Minute
	upTime        = 3 * time.Second

	methodProxy  = "proxy"
	methodSocket = "socket"
	methodSignal = "poison-pill"

	afterRestart    = "Traefik restart failed: %v"
	afterCertChange = "Traefik restart after a certificate change failed: %v"
)

type restartArea interface {
	status(http.ResponseWriter, *call)
	now(http.ResponseWriter, *call)

	started()
	configured() bool
	reserve(http.ResponseWriter, *call) (settle func(restarted bool), ok bool)
	afterCertChange(*call) bool
}

type restart struct {
	*App
	limits *restartLimits
	past   *dockerhost.Past

	mu   sync.Mutex
	last string

	proxyMu   sync.Mutex
	proxyAt   time.Time
	proxyOpen bool
}

func newRestart(a *App) restartArea {
	return &restart{App: a, limits: newRestartLimits(a.cfg.RestartLimit, a.cfg.RestartTotalLimit, time.Now),
		past: &dockerhost.Past{Path: filepath.Join(a.cfg.BackupDir, dockerhost.PastFile), Log: a.log}}
}

type restartLimits struct {
	perCaller, total int
	now              func() time.Time

	mu      sync.Mutex
	callers map[string][]time.Time
	all     []time.Time
}

func newRestartLimits(perCaller, total int, now func() time.Time) *restartLimits {
	return &restartLimits{perCaller: perCaller, total: total, now: now, callers: map[string][]time.Time{}}
}

func recentRestarts(times []time.Time, now time.Time) []time.Time {
	for len(times) > 0 && now.Sub(times[0]) >= restartWindow {
		times = times[1:]
	}
	return times
}

func waitFor(times []time.Time, limit int, now time.Time) time.Duration {
	if limit <= 0 || len(times) < limit {
		return 0
	}
	return restartWindow - now.Sub(times[len(times)-limit])
}

func without(times []time.Time, at time.Time) []time.Time {
	for i, t := range times {
		if t.Equal(at) {
			return append(append([]time.Time{}, times[:i]...), times[i+1:]...)
		}
	}
	return times
}

func (l *restartLimits) makeRoom(now time.Time) {
	if len(l.callers) < maxCallers {
		return
	}
	for caller, times := range l.callers {
		if len(recentRestarts(times, now)) == 0 {
			delete(l.callers, caller)
		}
	}
	if len(l.callers) >= maxCallers {
		clear(l.callers)
	}
}

func (l *restartLimits) take(caller string) (giveBack func(), wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	mine := recentRestarts(l.callers[caller], now)
	l.all = recentRestarts(l.all, now)
	if wait = max(waitFor(mine, l.perCaller, now), waitFor(l.all, l.total, now)); wait > 0 {
		return nil, wait
	}
	if l.perCaller > 0 {
		l.makeRoom(now)
		l.callers[caller] = append(mine, now)
	}
	if l.total > 0 {
		l.all = append(l.all, now)
	}
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.all = without(l.all, now)
		if left := without(l.callers[caller], now); len(left) > 0 {
			l.callers[caller] = left
		} else {
			delete(l.callers, caller)
		}
	}, 0
}

func (s *restart) reserve(w http.ResponseWriter, c *call) (func(bool), bool) {
	giveBack, wait := s.limits.take(callerAddress(c.Request))
	if wait > 0 {
		seconds := max(1, int((wait+time.Second-1)/time.Second))
		s.log.Printf("restart: refused for %s, restart limit reached, retry in %d s", callerAddress(c.Request), seconds)
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		fail(w, http.StatusTooManyRequests, "restart_rate_limited", map[string]any{"seconds": seconds},
			fmt.Sprintf("Traefik was restarted several times in a row. Try again in %d s.", seconds))
		return nil, false
	}
	var once sync.Once
	return func(restarted bool) {
		once.Do(func() {
			if !restarted {
				giveBack()
			}
		})
	}, true
}

func (s *restart) usesDocker() bool {
	return s.cfg.RestartMethod == methodProxy || s.cfg.RestartMethod == methodSocket
}

func (s *restart) configured() bool {
	return s.usesDocker() || s.cfg.RestartMethod == methodSignal
}

func (s *restart) docker() (*dockerhost.Direct, error) {
	host := s.cfg.DockerHost
	if s.cfg.RestartMethod == methodSocket {
		host = ""
	}
	return dockerhost.OpenDirect(dockerhost.DirectOptions{Host: host, Getenv: s.cfg.Getenv, UserAgent: version.AgentUserAgent(), Proxy: reach.ProxyFrom(s.cfg.Getenv), Past: s.past})
}

func statusText(code int) string {
	return strings.TrimSpace(strconv.Itoa(code) + " " + http.StatusText(code))
}

func (s *restart) notFound() error {
	return fmt.Errorf("container %q not found", s.cfg.TraefikContainer)
}

func (s *restart) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dockerTime)
	defer cancel()
	d, err := s.docker()
	if err != nil {
		return err
	}
	defer d.Close()
	code, err := d.Inspect(ctx, s.cfg.TraefikContainer)
	switch {
	case err != nil:
		return errors.New("cannot reach the Docker API: " + d.Reason(err))
	case code >= 200 && code < 300, code == http.StatusForbidden:
		return nil
	case code == http.StatusNotFound:
		return s.notFound()
	case code == http.StatusUnauthorized:
		return fmt.Errorf("the Docker API refused the request (%s), check DOCKER_HOST", statusText(code))
	}
	return fmt.Errorf("the Docker API returned %s, check DOCKER_HOST and TRAEFIK_CONTAINER", statusText(code))
}

func (s *restart) restartContainer(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, dockerTime)
	defer cancel()
	d, err := s.docker()
	if err != nil {
		return err
	}
	defer d.Close()
	code, err := d.Restart(ctx, s.cfg.TraefikContainer)
	switch {
	case err != nil:
		return errors.New(d.Reason(err))
	case code == http.StatusNoContent:
		return nil
	case code == http.StatusNotFound:
		return s.notFound()
	case code == http.StatusForbidden:
		return errors.New("the Docker socket proxy refused the restart, set ALLOW_RESTARTS=1 and POST=1 on it")
	}
	return fmt.Errorf("docker API returned %s", statusText(code))
}

func (s *restart) setLast(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = text
}

func (s *restart) lastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *restart) soon(message string) {
	s.setLast("")
	s.background(func(ctx context.Context) {
		time.Sleep(restartWait)
		if err := s.restartContainer(ctx); err != nil {
			s.setLast(err.Error())
			s.failed("restart", message, err)
		}
	})
}

func (s *restart) signal() error {
	return fileio.WriteSignal(s.cfg.SignalFilePath, "restart", 0o644)
}

func (s *restart) now(w http.ResponseWriter, c *call) {
	settle, ok := s.reserve(w, c)
	if !ok {
		return
	}
	restarted := false
	defer func() { settle(restarted) }()
	switch {
	case s.usesDocker():
		if err := s.check(c.Context()); err != nil {
			fail(w, http.StatusInternalServerError, "docker_restart_failed", detail(err), "docker restart failed: "+err.Error())
			return
		}
		s.soon(afterRestart)
	case !s.configured():
		fail(w, http.StatusBadRequest, "restart_method_missing", nil, "RESTART_METHOD not configured or unsupported")
		return
	case s.cfg.SignalFilePath == "":
		fail(w, http.StatusBadRequest, "signal_file_missing", nil, "SIGNAL_FILE_PATH not configured")
		return
	default:
		if err := s.signal(); err != nil {
			fail(w, http.StatusInternalServerError, "signal_file_write_failed", detail(err), "failed to write signal file: "+err.Error())
			return
		}
	}
	restarted = true
	reply(w, map[string]any{"ok": true, "restarting": true})
}

func (s *restart) afterCertChange(c *call) bool {
	switch {
	case s.usesDocker():
		if err := s.check(c.Context()); err != nil {
			s.failed("restart", afterCertChange, err)
			return false
		}
		s.soon(afterCertChange)
		return true
	case !s.configured() || s.cfg.SignalFilePath == "":
		return false
	}
	if err := s.signal(); err != nil {
		s.failed("restart", afterCertChange, err)
		return false
	}
	return true
}

func (s *restart) traefikUp(ctx context.Context) bool {
	t := *s.traefik.(*traefik)
	t.limit = upTime
	_, err := t.ask(ctx, "/api/overview")
	return err == nil
}

func (s *restart) proxyTooOpen(ctx context.Context) bool {
	if s.cfg.RestartMethod != methodProxy || !dockerhost.UsesTCP(s.cfg.DockerHost) {
		return false
	}
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if !s.proxyAt.IsZero() && time.Since(s.proxyAt) < proxyKept {
		return s.proxyOpen
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), proxyTime)
	defer cancel()
	d, err := s.docker()
	if err != nil {
		return false
	}
	defer d.Close()
	s.proxyOpen = d.ListAllowed(ctx)
	s.proxyAt = time.Now()
	return s.proxyOpen
}

func (s *restart) started() {
	if s.cfg.RestartMethod != methodProxy || !dockerhost.UsesTCP(s.cfg.DockerHost) {
		return
	}
	if d, err := s.docker(); err != nil {
		s.log.Printf("Traefik cannot be restarted: %v", err)
		return
	} else {
		d.Close()
	}
	if dockerhost.Unverified(s.cfg.DockerHost, s.cfg.Getenv) {
		s.log.Printf("DOCKER_CERT_PATH is set without DOCKER_TLS_VERIFY: the certificate of the Docker API is not checked")
	}
	s.background(func(ctx context.Context) {
		if s.proxyTooOpen(ctx) {
			s.log.Printf("The Docker socket proxy allows more than restarting Traefik. Set CONTAINERS=0, ALLOW_RESTARTS=1 and POST=1 on the proxy")
		}
	})
}

func (s *restart) status(w http.ResponseWriter, c *call) {
	reply(w, map[string]any{
		"up":                s.traefikUp(c.Context()),
		"configured":        s.cfg.StaticConfigPath != "",
		"path":              s.cfg.StaticConfigPath,
		"restart_method":    s.cfg.RestartMethod,
		"traefik_container": s.cfg.TraefikContainer,
		"proxy_too_open":    s.proxyTooOpen(c.Context()),
		"restart_error":     s.lastError(),
	})
}
