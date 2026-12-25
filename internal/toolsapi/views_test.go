package toolsapi

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/version"
	"github.com/chr0nzz/traefik-manager/internal/version/versiontest"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func TestViewsMatchV1(t *testing.T) {
	at := time.Unix(1766000000, 250000000)
	m, cases := viewtest.Load(t, filepath.Join("testdata", "views.json.gz"))
	for _, c := range cases {
		if n, err := strconv.Atoi(c.RespHeaders["Content-Length"]); err == nil && (c.Method == "HEAD" && c.Path == "/openapi.yaml" || strings.Contains(c.RespBody, version.App)) {
			c.RespHeaders["Content-Length"] = strconv.Itoa(n + len(version.App) - len(versiontest.Recorded))
		}
	}
	viewtest.RunCases(t, m, cases, func(d viewtest.Deps) map[string]gate.Handler {
		for _, f := range []string{"api.html", "openapi.yaml"} {
			os.Chtimes(filepath.Join(d.Dir, "app", "static", f), at, at)
		}
		return (&API{AppDir: filepath.Join(d.Dir, "app"), Random: d.Random, Now: d.Now}).Handlers()
	}, nil)
}
