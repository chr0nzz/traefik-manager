package oidc

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	viewtest.CutLogs = regexp.MustCompile(`(?s)^(OIDC discovery failed(?: in callback)?|OIDC token exchange failed|OIDC userinfo fetch failed|OIDC login refused from \S+ - the ` +
		`(?:id_token (?:failed verification|is not a readable JWT)|keys at \S+ could not be read)).*`)
	viewtest.OwnCounters = regexp.MustCompile(`/oidc_callback/`)
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	m, cases := viewtest.Load(t, filepath.Join("testdata", "views.json.gz"))
	kinds, differ, signedIn := map[int]int{}, 0, 0
	for _, c := range cases {
		kinds[c.Status]++
		if c.Differs {
			differ++
		}
		if c.Files["notifications.yml"] != nil {
			signedIn++
		}
	}
	if len(cases) < 3000 || kinds[302] == 0 || kinds[429] == 0 || kinds[405] == 0 || differ == 0 || signedIn < 300 {
		t.Fatalf("%d cases, %v, %d differ, %d sign in", len(cases), kinds, differ, signedIn)
	}
	viewtest.RunCases(t, m, cases, func(d viewtest.Deps) map[string]gate.Handler {
		return (&API{Sessions: &signin.Sessions{Settings: d.Settings, Notify: d.Notify}, Random: d.Random, Reach: d.Reach}).Handlers()
	}, nil)
}
