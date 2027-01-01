package reach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/url"
	"strings"
	"syscall"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

const (
	checkFailure = "check failure"
	plainAnswer  = "server gave HTTP response to HTTPS client"
)

var kindText = map[string]string{
	"refused":      "connection refused",
	"no_route":     "no route to host",
	"network":      "network unreachable",
	"reset":        "connection reset",
	"closed":       "connection closed without a response",
	"timeout":      "connection timed out",
	"read_timeout": "timed out waiting for a response",
}

func Kind(err error) string {
	var dns *net.DNSError
	var blocked *BlockedError
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &blocked):
		return "blocked"
	case errors.As(err, &dns):
		if dns.IsTimeout {
			return "timeout"
		}
		return "dns"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	case errors.Is(err, syscall.EHOSTUNREACH):
		return "no_route"
	case errors.Is(err, syscall.ENETUNREACH):
		return "network"
	case errors.Is(err, syscall.ECONNRESET):
		return "reset"
	case errors.As(err, &verify), errors.As(err, &unknownAuthority), errors.As(err, &hostname),
		errors.As(err, &invalid), errors.As(err, &record), errors.As(err, &alert):
		return "tls"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "closed"
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		if strings.Contains(err.Error(), "awaiting response headers") || strings.Contains(err.Error(), "reading body") {
			return "read_timeout"
		}
		return "timeout"
	}
	if strings.Contains(err.Error(), "tls:") || strings.Contains(err.Error(), "x509:") || strings.Contains(err.Error(), plainAnswer) {
		return "tls"
	}
	return ""
}

func tlsReason(err error) string {
	text := err.Error()
	if strings.Contains(text, plainAnswer) {
		return plainAnswer
	}
	for _, marker := range []string{"x509: ", "tls: "} {
		if i := strings.Index(text, marker); i >= 0 {
			text = text[i:]
			break
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if len([]rune(text)) > 100 {
		text = string([]rune(text)[:100])
	}
	return text
}

func FailureReason(err error, rawURL string) *i18n.Spec {
	var blocked *BlockedError
	if errors.As(err, &blocked) {
		return blocked.Spec
	}
	var cred *CredentialError
	if errors.As(err, &cred) {
		return &i18n.Spec{Ctx: checkFailure, ID: CredentialText}
	}
	if IsNotStrong(err) {
		return &i18n.Spec{Ctx: checkFailure, ID: notStrong}
	}
	switch kind := Kind(err); kind {
	case "dns":
		host := ""
		if p, ok := parseRef(rawURL); ok {
			host = p.Host
		} else if u, err := url.Parse(rawURL); err == nil {
			host = strings.ToLower(u.Hostname())
		}
		if host != "" {
			return &i18n.Spec{Ctx: checkFailure, ID: "DNS name %(host)s does not resolve", Params: []i18n.Param{{Key: "host", Value: host}}}
		}
		return &i18n.Spec{Ctx: checkFailure, ID: "DNS name does not resolve"}
	case "tls":
		if r := tlsReason(err); r != "" {
			return &i18n.Spec{Ctx: checkFailure, ID: "TLS handshake failed (%(reason)s)", Params: []i18n.Param{{Key: "reason", Value: r}}}
		}
		return &i18n.Spec{Ctx: checkFailure, ID: "TLS handshake failed"}
	default:
		if t, ok := kindText[kind]; ok {
			return &i18n.Spec{Ctx: checkFailure, ID: t}
		}
	}
	return nil
}

func FailureText(err error, rawURL string, t *i18n.Translations) string {
	if s := FailureReason(err, rawURL); s != nil {
		return i18n.Render(s, t)
	}
	if rawURL != "" && !Usable(rawURL) {
		return t.Gettext("Invalid URL")
	}
	text := strings.Join(strings.Fields(err.Error()), " ")
	if len([]rune(text)) > 100 {
		text = string([]rune(text)[:100])
	}
	return text
}

func IsCertVerify(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var verify *tls.CertificateVerificationError
	return errors.As(err, &verify) || errors.As(err, &unknownAuthority) || errors.As(err, &hostname) || errors.As(err, &invalid)
}

func CertVerifyText(err error) string { return tlsReason(err) }
