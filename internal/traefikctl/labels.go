package traefikctl

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	roleLabel   = "traefik-manager.role"
	methodLabel = "traefik-manager.restart-method"
	staticLabel = "traefik-manager.static-config"
)

type listed struct {
	Names  []string
	Labels map[string]string
}

func (l listed) name() string {
	first := ""
	for _, n := range l.Names {
		n = strings.TrimLeft(n, "/")
		if !strings.Contains(n, "/") {
			return n
		}
		if first == "" {
			first = n
		}
	}
	return first
}

func (c *Control) ReadLabels(ctx context.Context, info, warn *log.Logger) map[string]string {
	out := map[string]string{}
	if _, err := dockerhost.Parse(c.getenv("DOCKER_HOST"), c.getenv); err != nil {
		if c.UsesDocker() {
			warn.Printf("DOCKER_HOST cannot be used, so Traefik cannot be restarted and traefik-manager labels are not read: give it as unix:///path, tcp://host:port or https://host:port")
		}
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, labelTimeout)
	defer cancel()
	list, err := c.containers(ctx)
	if err != nil {
		switch {
		case Refused(err):
			c.logUnreadable(info, warn)
		case errors.Is(err, context.DeadlineExceeded):
			warn.Printf("The Docker API did not answer in %d s, so traefik-manager labels are not read", int(labelTimeout.Seconds()))
		}
		return out
	}
	wanted := c.Container()
	for _, item := range list {
		name := item.name()
		if item.Labels[roleLabel] != "traefik" && name != wanted {
			continue
		}
		if v := item.Labels[methodLabel]; v != "" && c.getenv("RESTART_METHOD") == "" {
			out["RESTART_METHOD"] = v
		}
		if v := item.Labels[staticLabel]; v != "" && c.getenv("STATIC_CONFIG_PATH") == "" {
			out["STATIC_CONFIG_PATH"] = v
		}
		if c.getenv("TRAEFIK_CONTAINER") == "" {
			out["TRAEFIK_CONTAINER"] = name
		}
		for k, v := range out {
			if strings.IndexByte(v, 0) >= 0 {
				delete(out, k)
			}
		}
		info.Printf("Static config: read labels from Traefik container %s", settings.PyRepr(name))
		break
	}
	return out
}

func (c *Control) containers(ctx context.Context) ([]listed, error) {
	d, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer d.stop()
	body, err := d.call(ctx, http.MethodGet, d.api+"/containers/json", listQuery(-1), maxListBody)
	if err != nil {
		return nil, err
	}
	var list []listed
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, errors.New("the Docker API container list cannot be read")
	}
	return list, nil
}

func (c *Control) logUnreadable(info, warn *log.Logger) {
	to := info
	for _, k := range []string{"STATIC_CONFIG_PATH", "TRAEFIK_CONTAINER", "RESTART_METHOD"} {
		if c.getenv(k) == "" {
			to = warn
		}
	}
	to.Printf("The Docker API refused to list containers, so traefik-manager labels are not read. " +
		"Set STATIC_CONFIG_PATH, TRAEFIK_CONTAINER and RESTART_METHOD on Traefik Manager instead")
}
