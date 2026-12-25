package traefikctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
	"github.com/chr0nzz/traefik-manager/internal/version"
)

const (
	stopSeconds    = 10
	maxErrorBody   = 4 << 10
	maxVersionBody = 1 << 20
	maxListBody    = 32 << 20
)

var (
	callTimeout  = 60 * time.Second
	probeTimeout = 3 * time.Second
	labelTimeout = 15 * time.Second
)

var (
	errRedirect = errors.New("the Docker API answered with a redirect, which is not followed")
	errVersion  = errors.New("the Docker API version answer cannot be used")
)

var apiVersion = regexp.MustCompile(`^([0-9]{1,4})\.([0-9]{1,4})$`)

type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the Docker API answered HTTP %d", e.Code)
	}
	return fmt.Sprintf("the Docker API answered HTTP %d: %q", e.Code, e.Message)
}

func Refused(err error) bool {
	var s *StatusError
	return errors.As(err, &s) && s.Code == http.StatusForbidden
}

type docker struct {
	dockerhost.Conn
	api  string
	stop func()
}

func (c *Control) connect(ctx context.Context) (*docker, error) {
	ep, err := dockerhost.Parse(c.getenv("DOCKER_HOST"), c.getenv)
	if err != nil {
		return nil, err
	}
	d := &docker{Conn: dockerhost.Conn{Base: ep.Base, UserAgent: version.UserAgent()}, stop: func() {}}
	rt := c.Transport
	if rt == nil {
		t, err := ep.Transport(c.getenv)
		if err != nil {
			return nil, err
		}
		rt, d.stop = t, t.CloseIdleConnections
	}
	d.Client = dockerhost.NewClient(rt)
	body, err := d.call(ctx, http.MethodGet, "/version", "", maxVersionBody)
	if err != nil {
		d.stop()
		return nil, err
	}
	var v struct {
		ApiVersion string
	}
	if json.Unmarshal(body, &v) != nil || !usableVersion(v.ApiVersion) {
		d.stop()
		return nil, errVersion
	}
	d.api = "/v" + v.ApiVersion
	return d, nil
}

func usableVersion(v string) bool {
	m := apiVersion.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major > 1 || (major == 1 && minor >= 24)
}

func (d *docker) call(ctx context.Context, method, path, query string, most int64) ([]byte, error) {
	resp, err := d.Send(ctx, method, path, query)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 400:
		return nil, &StatusError{Code: resp.StatusCode, Message: errorMessage(resp.Body)}
	case resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified:
		return nil, errRedirect
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, most+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > most {
		return nil, errors.New("the Docker API answer is too large")
	}
	return body, nil
}

func errorMessage(r io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(r, maxErrorBody))
	var v struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	if len(v.Message) > 300 {
		v.Message = v.Message[:300]
	}
	return v.Message
}

func listQuery(limit int) string {
	return "limit=" + strconv.Itoa(limit) + "&all=0&size=0&trunc_cmd=0"
}
