package crowdsecapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/crowdsec"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/viewtest/decided"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

type more struct {
	Setting string            `json:"setting"`
	Caller  string            `json:"caller"`
	Request string            `json:"request"`
	Path    string            `json:"path"`
	Method  string            `json:"method"`
	Differs bool              `json:"differs"`
	Caches  map[string]any    `json:"caches"`
	Headers map[string]string `json:"cs_headers"`
}

func readMore(t *testing.T) []more {
	t.Helper()
	raw, _, err := decided.Load(filepath.Join("testdata", "views.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct{ Cases []more }
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v.Cases
}

type watched struct {
	gate.Handler
	header map[string]string
}

func (w *watched) Decide(c *gate.Call) bool { return w.Handler.(gate.Decider).Decide(c) }

func (w *watched) Serve(c *gate.Call) gate.Reply {
	r := w.Handler.Serve(c)
	w.header = map[string]string{}
	for k, v := range r.Header {
		w.header[http.CanonicalHeaderKey(k)] = oneValue(v)
	}
	return r
}

func oneValue(v any) string {
	if l, ok := v.([]string); ok {
		return strings.Join(l, ", ")
	}
	return v.(string)
}

func plainNumbers(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case map[string]any:
		for k := range x {
			x[k] = plainNumbers(x[k])
		}
	case []any:
		for i := range x {
			x[i] = plainNumbers(x[i])
		}
	}
	return v
}

func checkCaches(t *testing.T, id, dir string, want map[string]any, before map[string]string) {
	t.Helper()
	for name, w := range want {
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if w == nil || err != nil {
			if (w == nil) != (err != nil) {
				t.Errorf("%s: %s there %v, want %v", id, name, err == nil, w != nil)
			}
			continue
		}
		if w == "same" {
			if string(raw) != before[name] {
				t.Errorf("%s: %s was written: %s", id, name, raw)
			}
			continue
		}
		var got map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&got); err != nil {
			t.Errorf("%s: %s: %v", id, name, err)
			continue
		}
		if fmt.Sprint(got["owner"]) != fmt.Sprint(os.Getpid()) {
			t.Errorf("%s: %s owner %v", id, name, got["owner"])
		}
		delete(got, "owner")
		if g, w := plainNumbers(got), plainNumbers(w); !reflect.DeepEqual(g, w) {
			t.Errorf("%s: %s\n got %v\nwant %v", id, name, g, w)
		}
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %s mode %o", id, name, st.Mode().Perm())
		}
	}
}

func TestViewsMatchV1(t *testing.T) {
	cases := readMore(t)
	i, checked := 0, 0
	var finish func()
	viewtest.Run(t, filepath.Join("testdata", "views.json.gz"), func(d viewtest.Deps) map[string]gate.Handler {
		if finish != nil {
			finish()
		}
		c := cases[i]
		id := fmt.Sprintf("%d %s/%s/%s %s", i, c.Setting, c.Caller, c.Request, c.Path)
		i++
		before := map[string]string{}
		for _, name := range []string{crowdsec.DecisionsName, crowdsec.AlertsName} {
			path := filepath.Join(d.Dir, name)
			if b, err := os.ReadFile(path); err == nil {
				before[name] = strings.ReplaceAll(string(b), `"<PID>"`, fmt.Sprint(os.Getpid()))
				os.WriteFile(path, []byte(before[name]), 0o644)
			}
		}
		api := &API{Settings: d.Settings, Notify: d.Notify, Client: &crowdsec.Client{Reach: d.Reach, Store: crowdsec.Files{Dir: d.Dir}, Now: d.Now}}
		out := map[string]gate.Handler{}
		for k, h := range api.Handlers() {
			out[k] = &watched{Handler: h}
		}
		finish = func() {
			if c.Differs {
				return
			}
			checked++
			checkCaches(t, id, d.Dir, c.Caches, before)
			want := map[string]string{}
			for k, v := range c.Headers {
				want[http.CanonicalHeaderKey(k)] = v
			}
			for _, h := range out {
				if got := h.(*watched).header; got != nil && !reflect.DeepEqual(got, want) {
					t.Errorf("%s: headers %v, want %v", id, got, want)
				}
			}
		}
		return out
	})
	finish()
	if i != len(cases) || checked < 1500 {
		t.Errorf("%d of %d cases, %d caches checked", i, len(cases), checked)
	}
}
