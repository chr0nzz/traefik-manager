package dockerhost

import (
	"crypto/tls"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const DefaultSocket = "/var/run/docker.sock"

var (
	ErrUnsupported = errors.New("this DOCKER_HOST form is not read by Go")
	errName        = errors.New("not a container name")
	errSSH         = errors.New("DOCKER_HOST with ssh:// is not supported, use tcp://, https:// or unix://")
	errScheme      = errors.New("DOCKER_HOST has an unknown scheme, use tcp://, http://, https:// or unix://")
	errAddress     = errors.New("DOCKER_HOST is not a valid address")
	errNoHome      = errors.New("DOCKER_TLS_VERIFY is set, but DOCKER_CERT_PATH does not say where the certificates are")
)

var (
	tcpHost  = regexp.MustCompile(`^(?:(?i:(tcp|https?))://)?((?:[A-Za-z0-9._-]+|\[[0-9A-Fa-f:.]+\]):([0-9]{1,5}))((?:/[A-Za-z0-9._~-]+)*)/*$`)
	unixHost = regexp.MustCompile(`^(?:http\+)?unix://([A-Za-z0-9._+/ -]*)$`)
)

type tlsSetup struct {
	on     bool
	verify bool
}

type Endpoint struct {
	Socket string
	Base   string
	tls    tlsSetup
}

func tlsFrom(getenv func(string) string) tlsSetup {
	verify := getenv("DOCKER_TLS_VERIFY") != ""
	return tlsSetup{on: verify || getenv("DOCKER_CERT_PATH") != "", verify: verify}
}

func bundleOf(getenv func(string) string) string {
	if bundle := getenv("REQUESTS_CA_BUNDLE"); bundle != "" {
		return bundle
	}
	return getenv("CURL_CA_BUNDLE")
}

func certFolder(getenv func(string) string) (string, error) {
	if dir := getenv("DOCKER_CERT_PATH"); dir != "" {
		return dir, nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", errNoHome
	}
	return filepath.Join(home, ".docker"), nil
}

func (s tlsSetup) config(getenv func(string) string) (*tls.Config, error) {
	cfg, files := &tls.Config{MinVersion: tls.VersionTLS12}, reach.TLSFiles{}
	bundle := bundleOf(getenv)
	if s.on {
		dir, err := certFolder(getenv)
		if err != nil {
			return nil, err
		}
		files.Cert, files.Key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		files.CA = filepath.Join(dir, "ca.pem")
	}
	if !s.verify {
		files.CA = bundle
		cfg.InsecureSkipVerify = s.on && bundle == ""
	}
	if err := files.Apply(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func tcpEndpoint(scheme, rest string, getenv func(string) string) Endpoint {
	ep := Endpoint{tls: tlsFrom(getenv)}
	switch scheme = strings.ToLower(scheme); {
	case scheme == "https", scheme != "http" && ep.tls.on:
		ep.Base = "https://" + rest
	default:
		ep.Base, ep.tls = "http://"+rest, tlsSetup{}
	}
	return ep
}

func Parse(raw string, getenv func(string) string) (Endpoint, error) {
	addr := strings.TrimSpace(raw)
	if raw == "" || addr == "unix://" {
		return Endpoint{Socket: DefaultSocket, Base: "http://localhost"}, nil
	}
	if m := unixHost.FindStringSubmatch(addr); m != nil {
		path := strings.TrimRight(m[1], "/")
		if path == "" {
			return Endpoint{}, ErrUnsupported
		}
		if !strings.HasPrefix(path, "/") {
			host, rest, _ := strings.Cut(path, "/")
			path = "/" + strings.ToLower(host) + "/" + rest
		}
		return Endpoint{Socket: path, Base: "http://localhost"}, nil
	}
	if m := tcpHost.FindStringSubmatch(addr); m != nil {
		port, _ := strconv.Atoi(m[3])
		if port < 1 || port > 65535 || strings.Contains(m[4]+"/", "/../") || strings.Contains(m[4]+"/", "/./") {
			return Endpoint{}, ErrUnsupported
		}
		return tcpEndpoint(m[1], m[2]+m[4], getenv), nil
	}
	return Endpoint{}, ErrUnsupported
}

func parseDirect(raw string, getenv func(string) string) (Endpoint, error) {
	addr := strings.TrimSpace(raw)
	if path, ok := strings.CutPrefix(addr, "unix://"); ok && (strings.HasPrefix(path, "/") || strings.HasPrefix(path, "@")) {
		return Endpoint{Socket: path, Base: "http://localhost"}, nil
	}
	if ep, err := Parse(addr, getenv); err == nil {
		return ep, nil
	}
	scheme, rest, found := strings.Cut(addr, "://")
	if !found {
		scheme, rest = "tcp", addr
	}
	switch strings.ToLower(scheme) {
	case "tcp", "http", "https":
	case "ssh":
		return Endpoint{}, errSSH
	default:
		return Endpoint{}, errScheme
	}
	rest = strings.TrimRight(rest, "/")
	u, err := url.Parse("http://" + rest)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(rest, "?#") {
		return Endpoint{}, errAddress
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return Endpoint{}, errAddress
		}
	}
	return tcpEndpoint(scheme, rest, getenv), nil
}
