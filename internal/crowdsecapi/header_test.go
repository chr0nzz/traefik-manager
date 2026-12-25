package crowdsecapi

import (
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
)

func TestStaleHeaderIsPlainText(t *testing.T) {
	for in, want := range map[string]string{"plain text.": "plain text.", "a\r\nX-Evil: 1\x00\x7f": "a  X-Evil: 1  ", "\u00fc\u2603\U0001f600": "???", strings.Repeat("x", 5000): strings.Repeat("x", maxHeader)} {
		if got := headerText(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	var r gate.Reply
	markStale(&r, staleNote(nil))
	if r.Header != nil {
		t.Errorf("%v", r.Header)
	}
	markStale(&r, staleNote(&crowdsec.Stale{Age: 7300, Reason: "R\u00e9ason\n"}))
	got := ""
	for _, v := range r.Header {
		got += oneValue(v)
	}
	if got != "CrowdSec has not answered for 2 hours, so these decisions are the last ones read and may be out of date. R?ason " {
		t.Errorf("%q", got)
	}
}
