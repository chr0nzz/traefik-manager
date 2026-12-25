package reach

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func TestFailuresOfTheResolverAndTheKernelLikeV1(t *testing.T) {
	const url = "https://app.example.test/"
	for name, c := range map[string]struct {
		err        error
		kind, text string
	}{
		"a resolver that asks to try again": {&net.OpError{Op: "dial", Err: &net.DNSError{Err: "server misbehaving", Name: "app.example.test", IsTemporary: true}}, "dns", "DNS name app.example.test does not resolve"},
		"a connect timeout of the kernel":   {&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ETIMEDOUT)}, "timeout", ""},
		"a refusal inside a system call":    {&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, "refused", ""},
		"no route inside a system call":     {&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}, "no_route", ""},
	} {
		if got := Kind(c.err); got != c.kind {
			t.Errorf("%s: %q, want %q", name, got, c.kind)
		}
		if got := FailureText(c.err, url, i18n.Null); got == "" || c.text != "" && got != c.text {
			t.Errorf("%s: %q, want %q", name, got, c.text)
		}
	}
	if got := Kind(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EPERM)}); got == "timeout" || got == "refused" {
		t.Errorf("an error without a kind of its own is %q", got)
	}
}

func TestTLSToAPlainPortIsATLSFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	url := strings.Replace(srv.URL, "http://", "https://", 1)
	_, err := (&HTTPGetter{Client: NewHTTPClient(noEnv)}).Get(context.Background(), url)
	if Kind(err) != "tls" || !strings.HasPrefix(FailureText(err, url, i18n.Null), "TLS handshake failed (") {
		t.Errorf("%q %q", Kind(err), FailureText(err, url, i18n.Null))
	}
}
