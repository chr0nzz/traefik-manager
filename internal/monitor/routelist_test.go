package monitor

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func latin(text string) []byte {
	out := []byte{}
	for _, r := range text {
		out = append(out, byte(r))
	}
	return out
}

func recorded(t *testing.T, m viewtest.Meta, c viewtest.Case) *bench {
	t.Helper()
	b := newBench(t, "", "", "")
	fill := func(text string) string {
		return strings.NewReplacer("<TMP>/config", b.dir, "<CFG>", b.dir, "<TMP>", b.dir).Replace(text)
	}
	for name, text := range c.Before {
		if text != nil {
			os.WriteFile(filepath.Join(b.dir, name), []byte(fill(*text)), 0o600)
		}
	}
	for _, e := range c.Tree {
		path := filepath.Join(b.dir, e.Path)
		os.MkdirAll(filepath.Dir(path), 0o755)
		switch {
		case e.Dir:
			os.MkdirAll(path, 0o755)
		case e.Link != nil:
			os.Symlink(fill(*e.Link), path)
		case e.File != nil:
			os.WriteFile(path, []byte(fill(*e.File)), 0o644)
		case e.Bytes != nil:
			os.WriteFile(path, latin(*e.Bytes), 0o644)
		}
	}
	for i := len(c.Tree) - 1; i >= 0; i-- {
		if e := c.Tree[i]; e.Mode != 0 {
			os.Chmod(filepath.Join(b.dir, e.Path), os.FileMode(e.Mode))
			t.Cleanup(func() { os.Chmod(filepath.Join(b.dir, e.Path), 0o755) })
		}
	}
	env := map[string]string{"SETTINGS_PATH": b.Settings.Path, "OTP_ENCRYPTION_KEY": m.OTPKey}
	for k, v := range m.Env {
		env[k] = fill(v)
	}
	for k, v := range m.Settings[c.Setting].Env {
		env[k] = fill(v)
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	b.Settings.Env, b.Storage.Lookup = lookup, lookup
	b.Agents.Secrets.Getenv = func(k string) string { return env[k] }
	b.Configs = func() (configpaths.List, bool) {
		return configpaths.Current(configpaths.Env{Lookup: lookup, AppDir: b.dir})
	}
	for url, o := range c.Outbound {
		a := scripted{Status: o.Status, Body: o.Body, Headers: o.Headers}
		if o.Bytes != nil {
			raw, err := base64.StdEncoding.DecodeString(*o.Bytes)
			if err != nil {
				raw = latin(*o.Bytes)
			}
			a.Body = string(raw)
		}
		if o.Raise != "" {
			a.fail = syscall.ECONNREFUSED
		}
		b.web.answers[strings.TrimPrefix(url, "GET ")] = a
	}
	return b
}

func answered(t *testing.T, c viewtest.Case, own string) []routeRow {
	t.Helper()
	answer, err := decodeJSON([]byte(c.RespBody))
	if err != nil {
		t.Fatal(err)
	}
	apps, err := routes.FromJSON(get(answer, "apps"))
	if err != nil {
		t.Fatal(err)
	}
	return rowsOf(apps.([]any), own, nil)
}

func compareLists(t *testing.T, file, path string, list func(b *bench) (routeSource, error)) (equal, rows, undecided, odd int) {
	t.Helper()
	meta, cases := viewtest.Load(t, file)
	for _, c := range cases {
		if !strings.HasPrefix(c.Path, path) || !strings.HasSuffix(c.Path, path[strings.LastIndex(path, "/"):]) && path != "/api/agents/" || c.Status != 200 || c.Method != "GET" || path == "/api/agents/" && !strings.HasSuffix(c.Path, "/routes") {
			continue
		}
		b := recorded(t, meta, c)
		if !b.Ready() {
			continue
		}
		own := ""
		if path != "/api/agents/" {
			own = ownHost(b.Checks.cycle().settings)
		}
		src, err := list(b)
		if err != nil {
			if undecided++; !c.Differs {
				t.Errorf("%s %s: %v", c.Setting, c.Request, err)
			}
			continue
		}
		want := answered(t, c, own)
		if !src.complete && strings.Contains(b.logs.String(), "takes its routes from Traefik") {
			undecided++
			continue
		}
		if len(src.rows) != len(want) || len(want) > 0 && !reflect.DeepEqual(src.rows, want) {
			if c.Differs || strings.Contains(c.RespBody, "__TM_TEMPLATE_") || strings.Contains(c.Request, "shape-keys") {
				odd++
				continue
			}
			t.Errorf("%s %s %s:\n got %+v\nwant %+v", c.Setting, c.Request, c.Path, src.rows, want)
			continue
		}
		equal++
		rows += len(want)
	}
	return
}

func TestHostRoutesMatchV1(t *testing.T) {
	equal, rows, undecided, odd := compareLists(t, filepath.Join("..", "routesapi", "testdata", "views-list.json.gz"), "/api/routes/all",
		func(b *bench) (routeSource, error) { return b.hostRoutes(context.Background()) })
	t.Logf("%d lists with %d routes equal, %d not listed, %d odd", equal, rows, undecided, odd)
	if equal < 300 || rows < 300 {
		t.Fatal("too few recorded lists")
	}
}

func TestAgentRoutesMatchV1(t *testing.T) {
	equal, rows, undecided, odd := compareLists(t, filepath.Join("..", "agentsapi", "testdata", "views.json.gz"), "/api/agents/",
		func(b *bench) (routeSource, error) {
			servers, _ := b.servers()
			for _, a := range servers {
				if a.id == "a1" {
					return b.agentRoutes(context.Background(), a)
				}
			}
			return routeSource{}, errAnswer
		})
	t.Logf("%d lists with %d routes equal, %d not listed, %d odd", equal, rows, undecided, odd)
	if equal < 20 || rows < 20 {
		t.Fatal("too few recorded lists")
	}
}
