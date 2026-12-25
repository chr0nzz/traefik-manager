package gate

import (
	"net/http"
	"strings"
	"testing"
)

func TestPolicyIsOnEveryAnswerABrowserShows(t *testing.T) {
	for ctype, page := range map[string]bool{
		"text/html; charset=utf-8": true, "TEXT/HTML": true, "text/plain": true, "image/svg+xml; charset=utf-8": true,
		"application/xhtml+xml": true, "text/xml": true, "application/xml": true,
		"application/json": false, "image/png": false, "text/css": false, "text/javascript": false, "": false,
	} {
		h := http.Header{"Content-Type": {ctype}}
		if SetPolicy(h); (h.Get(PolicyHeader) == ContentPolicy) != page {
			t.Errorf("%q: policy %q", ctype, h.Get(PolicyHeader))
		}
	}
}

func TestPolicyAllowsNoOtherServerAndNoEval(t *testing.T) {
	rules := map[string]string{}
	for _, rule := range strings.Split(ContentPolicy, "; ") {
		name, value, _ := strings.Cut(rule, " ")
		rules[name] = value
	}
	for name, value := range rules {
		if name != "img-src" && strings.Contains(value, "http") || strings.Contains(value, "*") || strings.Contains(value, "unsafe-eval") {
			t.Errorf("%s %s", name, value)
		}
	}
	for name, want := range map[string]string{"default-src": "'self'", "connect-src": "'self'", "object-src": "'none'", "base-uri": "'none'", "frame-ancestors": "'none'"} {
		if rules[name] != want {
			t.Errorf("%s %q, want %q", name, rules[name], want)
		}
	}
	if _, ok := rules["form-action"]; ok {
		t.Error("form-action stops a sign-in proxy that redirects after a form")
	}
}
