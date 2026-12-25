package gate

import (
	"bytes"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

type loggingDecider struct {
	stubHandler
	goServes bool
}

func (h *loggingDecider) Decide(c *Call) bool {
	c.Warn().Printf("decide warn")
	c.Error().Print("decide error")
	c.Info().Println("decide info")
	c.FlaskError().Printf("decide flask")
	return h.goServes
}

func (h *loggingDecider) Serve(c *Call) Reply {
	c.Warn().Printf("serve warn")
	return h.stubHandler.Serve(c)
}

func TestDecideLogsOnlyWhenGoAnswers(t *testing.T) {
	for _, goServes := range []bool{true, false} {
		dir := t.TempDir()
		path := filepath.Join(dir, "manager.yml")
		os.WriteFile(path, []byte(authed), 0o600)
		var warn, errl, info, flask bytes.Buffer
		g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
			Getenv: func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] },
			Warn:   log.New(&warn, "W ", 0), Error: log.New(&errl, "E ", 0), Info: log.New(&info, "I ", 0),
			FlaskErr: log.New(&flask, "F ", 0),
			Handlers: map[string]Handler{"api_otp_status": &loggingDecider{goServes: goServes}},
			Rates:    &auth.RateStore{ConfigDir: dir}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
		r.AddCookie(signedIn(t))
		g.ServeHTTP(httptest.NewRecorder(), r)
		all := warn.String() + errl.String() + info.String() + flask.String()
		if !goServes {
			if strings.Contains(all, "decide") || strings.Contains(all, "serve") {
				t.Fatalf("refused but logged: %q", all)
			}
			continue
		}
		for _, c := range []struct{ buf, want string }{
			{warn.String(), "W decide warn\nW serve warn\n"}, {errl.String(), "E decide error\n"},
			{info.String(), "I decide info\n"}, {flask.String(), "F decide flask\n"},
		} {
			if !strings.Contains(c.buf, c.want) {
				t.Errorf("got %q, want %q", c.buf, c.want)
			}
		}
	}
}

type concurrentDecider struct{ stubHandler }

func (h *concurrentDecider) Decide(c *Call) bool {
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 20 {
				c.Warn().Printf("held %d %d", i, j)
			}
		}()
	}
	wg.Wait()
	return true
}

func TestHeldLogsFromSeveralGoroutines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manager.yml")
	os.WriteFile(path, []byte(authed), 0o600)
	var warn bytes.Buffer
	g, err := New(Config{AppDir: dir, SecretKey: []byte(unitKey), LocaleDir: t.TempDir(),
		Getenv:   func(k string) string { return map[string]string{"SETTINGS_PATH": path}[k] },
		Warn:     log.New(&warn, "", 0),
		Handlers: map[string]Handler{"api_otp_status": &concurrentDecider{}},
		Rates:    &auth.RateStore{ConfigDir: dir}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/auth/otp/status", nil)
	r.AddCookie(signedIn(t))
	g.ServeHTTP(httptest.NewRecorder(), r)
	if n := strings.Count(warn.String(), "held "); n != 32*20 {
		t.Fatalf("%d held lines, want %d", n, 32*20)
	}
}
