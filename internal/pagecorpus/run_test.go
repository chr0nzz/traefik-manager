package pagecorpus

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type recorded struct {
	d Deps
}

func (recorded) Prepare(*gate.Call) bool         { return true }
func (recorded) Limits(*gate.Call) []*gate.Limit { return nil }

func (h recorded) Serve(c *gate.Call) gate.Reply {
	for _, s := range *h.d.Case.Sent {
		h.d.Reach.Getter.(reach.Sender).Send(context.Background(), &reach.Request{Method: s.Method, URL: s.URL, Header: s.Headers,
			Timeout: time.Duration(s.Timeout * float64(time.Second))})
	}
	c.Pop("_flashes")
	if _, ok := c.Session()["csrf_token"]; !ok {
		c.Set("csrf_token", h.d.Random.TokenHex(32))
	}
	body := asGo(h.d.Case.Page)
	if h.d.Case.Runs == nil {
		body = strings.ReplaceAll(h.d.Case.RespBody, "\n  ", "")
	}
	return gate.Reply{Status: h.d.Case.Status, Ctype: h.d.Case.RespCtype, Body: []byte(body)}
}

func asGo(page string) string {
	return strings.ReplaceAll(page, "const MULTI_CONFIG         = ", "const MULTI_CONFIG = ")
}

func TestIndexCasesRunThroughTheGate(t *testing.T) {
	corpus, js := Load(t), NewScripts(t)
	ran := 0
	for _, c := range corpus.Cases {
		if c.Endpoint != "index" && c.Endpoint != "static_manifest" {
			continue
		}
		ran++
		RunCase(t, corpus, js, c, func(d Deps) map[string]gate.Handler {
			if d.AssetVersion != corpus.AssetVersion || d.AssetVersion == "" {
				t.Fatal("no asset version")
			}
			return map[string]gate.Handler{"index": recorded{d}, "static_manifest": recorded{d}}
		})
	}
	if ran < 100 {
		t.Fatalf("only %d index cases", ran)
	}
}

func TestPickedCases(t *testing.T) {
	pick := Endpoints("index", "login")
	for endpoint, want := range map[string]bool{"index": true, "login": true, "setup": false, "": false} {
		if pick(Case{Endpoint: endpoint}) != want {
			t.Errorf("%q", endpoint)
		}
	}
	Run(t, func(c Case) bool { return c.Request == "index/anonymous" || c.Request == "index/settings-unreadable" },
		func(Deps) map[string]gate.Handler { return map[string]gate.Handler{"index": recorded{}} })
}

func TestContentLengthIsTheLengthOfThePage(t *testing.T) {
	for value, want := range map[string]bool{"3": true, "4": false, "": false} {
		if rightLength(http.Header{"Content-Length": {value}}, []byte("abc")) != want {
			t.Errorf("%q", value)
		}
	}
}
