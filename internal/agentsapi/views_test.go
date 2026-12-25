package agentsapi

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentstore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/authapi"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

func fromDeps(d viewtest.Deps) *API {
	git := &gitbackup.Runner{BackupDir: filepath.Join(d.Dir, "backups")}
	return &API{
		Settings: d.Settings, Reach: d.Reach, Random: d.Random,
		Agents:      agentstore.Open(d.Settings.Path, d.Settings.Secrets, d.Settings.Info, d.Settings.Warn),
		Confirm:     &authapi.API{Settings: d.Settings, Lookup: d.Lookup},
		Paths:       configpaths.Env{Lookup: d.Lookup, AppDir: d.Dir},
		Limits:      traefikctl.NewLimits(&auth.RateStore{ConfigDir: d.Dir, Now: d.Now}, d.Lookup),
		RemoveClone: func(ctx context.Context, id string) error { return git.Reset(ctx, gitbackup.AgentRepo(id)) },
	}
}

func TestViewsMatchV1(t *testing.T) {
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		return fromDeps(d).Handlers()
	})
}

type pushCase struct {
	Request string      `json:"request"`
	Method  string      `json:"method"`
	Pushed  [][2]string `json:"pushed"`
}

func pushCases(t *testing.T, path string) []pushCase {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Cases []pushCase `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v.Cases
}

func TestProxyMatchesV1(t *testing.T) {
	path, _ := filepath.Abs(filepath.Join("testdata", "proxy.json.gz"))
	var got [][][2]string
	viewtest.Run(t, path, func(d viewtest.Deps) map[string]gate.Handler {
		api := fromDeps(d)
		got = append(got, [][2]string{})
		n := len(got) - 1
		api.AutoPush = func(id, action string) { got[n] = append(got[n], [2]string{id, action}) }
		api.StaticWarnings = staticedit.Warnings
		return api.Handlers()
	})
	for i, c := range pushCases(t, path) {
		if !reflect.DeepEqual(got[i], c.Pushed) {
			t.Errorf("%s %s: pushed %v, v1 %v", c.Method, c.Request, got[i], c.Pushed)
		}
	}
}
