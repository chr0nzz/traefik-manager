package settingsapi

import (
	"errors"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestWebhookErrorHidesSecretsAndIsCut(t *testing.T) {
	st := webhookState{url: "https://hook.test/api/webhooks/1/PATHSECRET", pass: "LONGPASSWORD"}
	err := errors.New("post " + st.url + " failed for user:" + st.pass + " " + strings.Repeat("x", 200))
	got := webhookError(err, st, nil)
	if strings.Contains(got, "PATHSECRET") || strings.Contains(got, "LONGPASSWORD") {
		t.Fatalf("secret shown: %q", got)
	}
	if n := len([]rune(got)); n > 120 {
		t.Fatalf("not cut: %d runes", n)
	}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	if got := webhookError(refused, st, nil); got != "connection refused" {
		t.Fatalf("refused: %q", got)
	}
	host := strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + ".test"
	dns := &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	if got := webhookError(dns, webhookState{url: "https://" + host + "/x"}, nil); len([]rune(got)) != 120 {
		t.Fatalf("long DNS text not cut to 120: %d %q", len([]rune(got)), got)
	}
	long := webhookState{url: "https://hook.test/x", pass: ""}
	if got := webhookError(errors.New(strings.Repeat("é", 300)), long, nil); len([]rune(got)) > 120 {
		t.Fatalf("not cut: %d", len([]rune(got)))
	}
}

func TestWebhookBodiesMatchPythonJSON(t *testing.T) {
	cases := map[string]string{
		"discord": `{"embeds": [{"title": "Traefik Manager webhook test", "color": 5809919, "footer": {"text": "Traefik Manager - TS"}}]}`,
		"slack":   `{"text": ":information_source: *Traefik Manager* - Traefik Manager webhook test"}`,
		"ntfy":    `Traefik Manager webhook test`,
		"Discord": `{"event": "info", "message": "Traefik Manager webhook test", "timestamp": "TS"}`,
	}
	for wtype, want := range cases {
		if got := string(webhookRequest(webhookState{url: "https://h.test/", wtype: wtype}, "TS").Body); got != want {
			t.Errorf("%s: %s", wtype, got)
		}
	}
	if q := pyQuote("a\"\\\n\u00e9\U0001f600<>&"); q != `"a\"\\\n\u00e9\ud83d\ude00<>&"` {
		t.Errorf("pyQuote: %s", q)
	}
}
