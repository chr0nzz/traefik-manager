package dockerhost

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

const (
	PastFile = ".docker-tls"
	maxPast  = 1 << 16
)

var errNoTLSNow = errors.New("this Docker API used TLS before and now answers without it. Nothing was restarted. " +
	"If that is right, remove DOCKER_TLS_VERIFY and DOCKER_CERT_PATH from the agent")

var errPastBroken = errors.New("the agent remembers in the file " + PastFile + " of its backup folder that a Docker API used TLS, but the file cannot be read. " +
	"Nothing was restarted. Give the file to the user the agent runs as, or delete it. To go on without TLS, remove DOCKER_TLS_VERIFY and DOCKER_CERT_PATH from the agent")

type Past struct {
	Path string
	Log  *log.Logger

	mu   sync.Mutex
	seen []string
	told bool
	sick bool
}

func addressLine(line string) bool {
	u, err := url.Parse("https://" + line)
	return err == nil && u.Hostname() != "" && u.Host == line
}

func (p *Past) broken(err error) bool {
	if !p.sick && p.Log != nil {
		p.Log.Printf("%s cannot be used (%v). The agent does not go on without TLS for the Docker API", p.Path, err)
	}
	p.sick = true
	return false
}

func (p *Past) read() (usable bool) {
	if p.Path == "" {
		return true
	}
	if _, err := os.Lstat(p.Path); errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.ENOTDIR) {
		return true
	}
	b, err := fileio.ReadRegularNoFollow(p.Path, maxPast)
	if err != nil {
		return p.broken(err)
	}
	lines := strings.Fields(strings.ToLower(string(b)))
	if len(lines) == 0 {
		return p.broken(errors.New("it is empty"))
	}
	for _, line := range lines {
		if !addressLine(line) {
			return p.broken(errors.New("it does not hold addresses"))
		}
		if !slices.Contains(p.seen, line) {
			p.seen = append(p.seen, line)
		}
	}
	p.sick = false
	return true
}

func (p *Past) refusesPlain(address string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	usable := p.read()
	if slices.Contains(p.seen, address) {
		return errNoTLSNow
	}
	if !usable {
		return errPastBroken
	}
	return nil
}

func (p *Past) tlsAnswered(address string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	usable := p.read()
	if slices.Contains(p.seen, address) {
		return
	}
	p.seen = append(p.seen, address)
	if p.Path == "" || !usable {
		return
	}
	if err := fileio.WriteAtomic(p.Path, []byte(strings.Join(p.seen, "\n")+"\n"), fileio.Options{Private: true}); err != nil && p.Log != nil {
		p.Log.Printf("The agent cannot remember that the Docker API uses TLS: %v", err)
	}
}

func (p *Past) plainAnswered(address string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.told || p.Log == nil {
		return
	}
	p.told = true
	p.Log.Printf("DOCKER_TLS_VERIFY or DOCKER_CERT_PATH is set, but the Docker API at %s answers without TLS. The agent uses it without TLS, as before 2.0. Remove the variables, or set DOCKER_HOST=https://... to allow TLS only", address)
}

func maybePlain(err error) bool {
	var record tls.RecordHeaderError
	if errors.As(err, &record) {
		return true
	}
	var dial *net.OpError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	switch text := err.Error(); {
	case errors.Is(err, context.Canceled), errors.As(err, &dns), errors.As(err, &cert), strings.Contains(text, "tls: "), strings.Contains(text, "x509: "):
		return false
	case errors.As(err, &dial) && dial.Op == "dial":
		return false
	}
	return true
}

func asksForTLS(host string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(host)), "https://")
}

func checkedConfig(getenv func(string) string) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	extra := []string{bundleOf(getenv)}
	if tlsFrom(getenv).on {
		if dir, err := certFolder(getenv); err == nil {
			extra = append(extra, filepath.Join(dir, "ca.pem"))
			if own := (&tls.Config{}); (reach.TLSFiles{Cert: filepath.Join(dir, "cert.pem"), Key: filepath.Join(dir, "key.pem")}).Apply(own) == nil {
				cfg.Certificates = own.Certificates
			}
		}
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	for _, file := range extra {
		if file == "" {
			continue
		}
		if pem, err := fileio.ReadRegular(file, 4<<20); err == nil {
			pool.AppendCertsFromPEM(pem)
		}
	}
	cfg.RootCAs = pool
	return cfg
}
