package logsapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/monitorpaths"
	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
)

const stamp = 1766000000

func TestMain(m *testing.M) {
	time.Local = time.UTC
	viewtest.SameBody = recordedDay
	os.Exit(m.Run())
}

func recordedDay(body string, recorded time.Time) string {
	now := time.Now().UTC()
	for _, written := range []time.Time{now, now.Add(-time.Minute)} {
		body = strings.ReplaceAll(body, `"db_date":"`+written.Format(time.DateOnly)+`"`, `"db_date":"`+recorded.Format(time.DateOnly)+`"`)
	}
	return body
}

type entry struct {
	Path, File, Link string
	Dir, Latin1      bool
	Mode             int
}

type more struct {
	Setting   string  `json:"setting"`
	Request   string  `json:"request"`
	Path      string  `json:"path"`
	Status    int     `json:"status"`
	Tree      []entry `json:"geo_tree"`
	Downloads struct {
		Script map[string][2]any `json:"script"`
		Sent   []string          `json:"sent"`
	} `json:"downloads"`
	Database map[string]*string `json:"database"`
}

func latin1(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

type downloads struct {
	script map[string][2]any
	sent   []string
}

func (d *downloads) Get(context.Context, string) (*reach.Response, error) {
	return nil, errors.New("not used")
}

func (d *downloads) Stream(_ context.Context, r *reach.Request, read func(*reach.Response, io.Reader) error) error {
	d.sent = append(d.sent, r.URL)
	if r.Connect != 90*time.Second || r.Timeout != 90*time.Second || r.Open || r.Insecure {
		return fmt.Errorf("unexpected request %+v", r)
	}
	a, ok := d.script[r.URL]
	if !ok {
		return read(&reach.Response{Status: 404}, strings.NewReader(""))
	}
	return read(&reach.Response{Status: int(a[0].(float64))}, strings.NewReader(string(latin1(a[1].(string)))))
}

func plant(t *testing.T, dir string, tree []entry) {
	t.Helper()
	fill := func(s string) string { return strings.ReplaceAll(s, "<CFG>", dir) }
	for _, e := range tree {
		p := filepath.Join(dir, e.Path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		switch {
		case e.Dir:
			os.MkdirAll(p, 0o755)
		case e.Link != "":
			os.Symlink(fill(e.Link), p)
		case e.Latin1:
			os.WriteFile(p, latin1(e.File), 0o644)
		default:
			os.WriteFile(p, []byte(fill(e.File)), 0o644)
		}
		if e.Link == "" && !e.Dir {
			os.Chtimes(p, time.Unix(stamp, 0), time.Unix(stamp, 0))
		}
		if e.Mode != 0 {
			os.Chmod(p, os.FileMode(e.Mode))
		}
	}
}

func TestViewsMatchV1(t *testing.T) {
	raw, _, err := decided.Load(filepath.Join("testdata", "views.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Cases []more }
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	i := 0
	var finish func()
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		if finish != nil {
			finish()
		}
		c := v.Cases[i]
		id := fmt.Sprintf("%d %s/%s", i, c.Setting, c.Request)
		i++
		os.WriteFile(filepath.Join(d.Dir, "dynamic.yml"), []byte("http:\n  routers: {}\n"), 0o644)
		plant(t, d.Dir, c.Tree)
		paths := &settings.Paths{Store: d.Settings, AppDir: d.Dir}
		monitorpaths.New(paths, d.Lookup)
		down := &downloads{script: c.Downloads.Script}
		api := &API{Settings: d.Settings, Paths: paths, Configs: configpaths.Env{Lookup: d.Lookup, AppDir: d.Dir}, Notify: d.Notify,
			Reach: &reach.Client{Getter: down}, Now: d.Now}
		finish = func() {
			if got, want := append([]string{}, down.sent...), append([]string{}, c.Downloads.Sent...); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: downloads %q, v1 %q", id, got, want)
			}
			for name, want := range c.Database {
				st, err := os.Stat(filepath.Join(d.Dir, name))
				got := "same"
				if err == nil && st.ModTime().Unix() != stamp {
					got = "new"
				}
				if (err != nil) != (want == nil) || (want != nil && got != *want) {
					t.Errorf("%s: %s %s %v", id, name, got, err)
				}
			}
		}
		return api.Handlers()
	})
	finish()
	if i != len(v.Cases) || i < 400 {
		t.Errorf("%d of %d cases", i, len(v.Cases))
	}
}
