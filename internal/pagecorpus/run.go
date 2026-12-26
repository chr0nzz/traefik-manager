package pagecorpus

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

const shownDifferences = 5

type Deps struct {
	viewtest.Deps
	Case         Case
	AssetVersion string
}

func Run(t *testing.T, pick func(Case) bool, handlers func(Deps) map[string]gate.Handler) {
	t.Helper()
	corpus, js := Load(t), NewScripts(t)
	ran := 0
	for _, c := range corpus.Cases {
		if !pick(c) {
			continue
		}
		ran++
		RunCase(t, corpus, js, c, handlers)
	}
	if ran == 0 {
		t.Fatal("no case of the page corpus was picked")
	}
}

func RunCase(t *testing.T, corpus *Corpus, js *Scripts, c Case, handlers func(Deps) map[string]gate.Handler) {
	t.Helper()
	same := func(id string, res *http.Response, body []byte) {
		if c.Method != http.MethodHead && !rightLength(res.Header, body) {
			t.Errorf("%s: Content-Length %q for %d bytes", id, res.Header.Get("Content-Length"), len(body))
		}
		res.Header.Del("Content-Length")
		if c.RespCtype == "application/manifest+json" && c.Method != http.MethodHead {
			if d := sameJSON(c.RespBody, string(body)); d != "" {
				t.Errorf("%s: %s", id, d)
			}
			return
		}
		if c.Runs == nil {
			if string(body) != c.RespBody {
				t.Errorf("%s:\n got %s\nwant %s", id, body, c.RespBody)
			}
			return
		}
		for _, d := range js.Compare(c.Page, WithoutLook(string(body)), shownDifferences) {
			t.Errorf("%s: %s", id, d)
		}
	}
	viewtest.RunCases(t, corpus.Meta, []viewtest.Case{c.Case}, func(d viewtest.Deps) map[string]gate.Handler {
		return handlers(Deps{Deps: d, Case: c, AssetVersion: corpus.AssetVersion})
	}, func(int) viewtest.SamePage { return same })
}

func Endpoints(names ...string) func(Case) bool {
	return func(c Case) bool {
		for _, n := range names {
			if c.Endpoint == n {
				return true
			}
		}
		return false
	}
}

func rightLength(h http.Header, body []byte) bool {
	return h.Get("Content-Length") == strconv.Itoa(len(body))
}
