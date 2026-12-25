package traefikctl

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	MethodProxy  = "proxy"
	MethodSocket = "socket"
	MethodSignal = "poison-pill"

	openProxyTTL = 300 * time.Second
)

type Control struct {
	Lookup    func(string) (string, bool)
	AppDir    string
	Transport http.RoundTripper
	Clock     func() time.Time
	Mounts    func() string

	mu      sync.Mutex
	checked time.Time
	host    string
	open    bool
}

func (c *Control) getenv(k string) string {
	v, _ := c.Lookup(k)
	return v
}

func (c *Control) env(k, def string) string {
	if v, ok := c.Lookup(k); ok {
		return v
	}
	return def
}

func (c *Control) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Control) Method() string     { return strings.ToLower(c.env("RESTART_METHOD", MethodProxy)) }
func (c *Control) Container() string  { return c.env("TRAEFIK_CONTAINER", "traefik") }
func (c *Control) SignalFile() string { return c.env("SIGNAL_FILE_PATH", "/signals/restart.sig") }

func (c *Control) UsesDocker() bool {
	m := c.Method()
	return m == MethodProxy || m == MethodSocket
}

func (c *Control) CanRestart() bool { return c.UsesDocker() || c.Method() == MethodSignal }

func (c *Control) Restart(ctx context.Context, info, errl *log.Logger) *i18n.Spec {
	switch method := c.Method(); method {
	case MethodProxy, MethodSocket:
		return c.restartContainer(ctx, info, errl)
	case MethodSignal:
		path := c.SignalFile()
		if err := c.writeSignal(path); err != nil {
			errl.Printf("Signal file write failed: %v", err)
			return &i18n.Spec{ID: "Signal file write failed - check SIGNAL_FILE_PATH (%(path)s)",
				Params: []i18n.Param{{Key: "path", Value: settings.PyRepr(path)}}}
		}
		info.Printf("Restart signal written: %s", path)
		return nil
	default:
		return &i18n.Spec{ID: "Unknown RESTART_METHOD: %(method)s", Params: []i18n.Param{{Key: "method", Value: settings.PyRepr(method)}}}
	}
}

func (c *Control) restartContainer(ctx context.Context, info, errl *log.Logger) *i18n.Spec {
	name := settings.PyRepr(c.Container())
	err := c.dockerRestart(context.WithoutCancel(ctx))
	if err == nil {
		info.Printf("Restarted Traefik container: %s", name)
		return nil
	}
	errl.Printf("Docker restart failed: %v", err)
	if Refused(err) {
		return &i18n.Spec{ID: "Docker restart failed: %(detail)s", Params: []i18n.Param{{Key: "detail", Value: &i18n.Spec{
			ID: "the Docker socket proxy refused the restart, set ALLOW_RESTARTS=1 and POST=1 on it"}}}}
	}
	return &i18n.Spec{ID: "Docker restart failed - check DOCKER_HOST and TRAEFIK_CONTAINER (%(container)s)",
		Params: []i18n.Param{{Key: "container", Value: name}}}
}

func (c *Control) dockerRestart(ctx context.Context) error {
	first, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	d, err := c.connect(first)
	if err != nil {
		return err
	}
	defer d.stop()
	path, err := dockerhost.ContainerPath(c.Container(), "/restart")
	if err != nil {
		return err
	}
	second, done := context.WithTimeout(ctx, callTimeout+stopSeconds*time.Second)
	defer done()
	_, err = d.call(second, http.MethodPost, d.api+path, "t=10", maxErrorBody)
	return err
}

func (c *Control) writeSignal(path string) error {
	i := strings.LastIndexByte(path, '/')
	if i < 0 {
		return &os.PathError{Op: "mkdir", Path: "", Err: syscall.ENOENT}
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(c.AppDir, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return fileio.WriteSignal(path, "", 0o666)
}

func (c *Control) ContainerFound(ctx context.Context) bool {
	first, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	d, err := c.connect(first)
	if err != nil {
		return Refused(err)
	}
	defer d.stop()
	path, err := dockerhost.ContainerPath(c.Container(), "/json")
	if err != nil {
		return false
	}
	second, done := context.WithTimeout(ctx, callTimeout)
	defer done()
	body, err := d.call(second, http.MethodGet, d.api+path, "", maxListBody)
	return Refused(err) || (err == nil && json.Valid(body))
}

func (c *Control) proxyHost() string {
	if c.Method() != MethodProxy {
		return ""
	}
	host := settings.PyStrip(c.getenv("DOCKER_HOST"))
	for _, scheme := range []string{"tcp://", "http://", "https://"} {
		if strings.HasPrefix(host, scheme) {
			return host
		}
	}
	return ""
}

func (c *Control) ProxyTooOpen(ctx context.Context) bool {
	host := c.proxyHost()
	if host == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.host == host && !c.checked.IsZero() && now.Sub(c.checked) < openProxyTTL {
		return c.open
	}
	c.open = c.listAllowed(context.WithoutCancel(ctx))
	c.checked, c.host = now, host
	return c.open
}

func (c *Control) listAllowed(ctx context.Context) bool {
	first, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	d, err := c.connect(first)
	if err != nil {
		return false
	}
	defer d.stop()
	second, done := context.WithTimeout(ctx, probeTimeout)
	defer done()
	body, err := d.call(second, http.MethodGet, d.api+"/containers/json", listQuery(1), maxListBody)
	return err == nil && json.Valid(body)
}

func (c *Control) WarnIfProxyTooOpen(ctx context.Context, warn *log.Logger) {
	if c.ProxyTooOpen(ctx) {
		warn.Printf("The Docker socket proxy at DOCKER_HOST allows more than restarting Traefik. Set CONTAINERS=0, " +
			"ALLOW_RESTARTS=1 and POST=1 on the proxy, see " +
			"https://traefik-manager.xyzlab.dev/static.html#restart-methods")
	}
}
