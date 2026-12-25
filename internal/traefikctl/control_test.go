package traefikctl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/dockerhost"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

func TestRestartAnswers(t *testing.T) {
	const refused = "Docker restart failed: the Docker socket proxy refused the restart, set ALLOW_RESTARTS=1 and POST=1 on it"
	const failed = "Docker restart failed - check DOCKER_HOST and TRAEFIK_CONTAINER ('traefik')"
	for _, c := range []struct {
		name string
		code int
		want string
	}{{"no content", 204, ""}, {"ok", 200, ""}, {"refused", 403, refused}, {"missing", 404, failed}, {"broken", 500, failed}, {"redirect", 307, failed}} {
		for _, method := range []string{"proxy", "socket", "Proxy"} {
			f := newFake(map[string]func(http.ResponseWriter, *http.Request){restartURL: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "/elsewhere")
				say(c.code, `{"message":"why\nnot"}`)(w, r)
			}})
			host := overTCP(t, f)
			if method == "socket" {
				host = overSocket(t, f)
			}
			var logs logged
			got := control(map[string]string{"DOCKER_HOST": host, "RESTART_METHOD": method}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR"))
			text := ""
			if got != nil {
				text = i18n.Render(got, i18n.Null)
			}
			if text != c.want {
				t.Errorf("%s/%s: %q, want %q", c.name, method, text, c.want)
			}
			if want := versionURL + "\n" + restartURL + "?t=10"; joined(f.requests()) != want {
				t.Errorf("%s/%s: asked Docker for\n%s\nwant\n%s", c.name, method, joined(f.requests()), want)
			}
			if strings.Contains(logs.text(), "ERROR") != (c.want != "") || strings.Count(logs.text(), "\n") != 1 {
				t.Errorf("%s/%s: logs %q", c.name, method, logs.text())
			}
		}
	}
}

func TestRestartOutlivesTheCaller(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	aborted := make(chan bool, 1)
	f := newFake(map[string]func(http.ResponseWriter, *http.Request){restartURL: func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-r.Context().Done():
			aborted <- true
		case <-release:
			aborted <- false
		}
		w.WriteHeader(204)
	}})
	ctx, cancel := context.WithCancel(context.Background())
	var logs logged
	ctl := control(map[string]string{"DOCKER_HOST": overTCP(t, f)})
	done := make(chan *i18n.Spec, 1)
	go func() { done <- ctl.Restart(ctx, logs.at("INFO"), logs.at("ERROR")) }()
	<-entered
	cancel()
	time.Sleep(100 * time.Millisecond)
	close(release)
	if <-aborted || <-done != nil {
		t.Fatalf("the restart was cut off when the browser went away: %s", logs.text())
	}
}

func TestSlowDockerIsGivenUp(t *testing.T) {
	short(t, &callTimeout, 100*time.Millisecond)
	stop := make(chan struct{})
	defer close(stop)
	f := &fakeDocker{answers: map[string]func(http.ResponseWriter, *http.Request){versionURL: func(w http.ResponseWriter, r *http.Request) { <-stop }}}
	var logs logged
	start := time.Now()
	if control(map[string]string{"DOCKER_HOST": overTCP(t, f)}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) == nil {
		t.Fatal("a silent Docker API counted as a restart")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("waited %v", time.Since(start))
	}
}

func TestDockerWaitsMatchV1(t *testing.T) {
	if callTimeout != 60*time.Second || probeTimeout != 3*time.Second || stopSeconds != 10 || openProxyTTL != 300*time.Second {
		t.Fatal("v1 waits 60 s, 3 s for the probe and 10 s more for the stop, and keeps the probe for 300 s")
	}
}

func TestVersionAnswerIsChecked(t *testing.T) {
	for _, body := range []string{``, `[]`, `{}`, `{"ApiVersion":5}`, `{"ApiVersion":"1.23"}`, `{"ApiVersion":"1.44/../x"}`, `{"ApiVersion":"../.."}`, `<html>`} {
		f := newFake(map[string]func(http.ResponseWriter, *http.Request){versionURL: say(200, body)})
		var logs logged
		if control(map[string]string{"DOCKER_HOST": overTCP(t, f)}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) == nil {
			t.Errorf("%s accepted", body)
		}
		if len(f.requests()) != 1 {
			t.Errorf("%s: went on with %v", body, f.requests())
		}
	}
	for v, want := range map[string]bool{"1.24": true, "1.9": false, "1.100": true, "2.0": true, "0.99": false, "1": false, "": false} {
		if usableVersion(v) != want {
			t.Errorf("usableVersion(%q) = %v", v, !want)
		}
	}
}

func TestContainerNameStaysOneSegment(t *testing.T) {
	for name, want := range map[string]string{
		"a/../../images/prune": "/containers/a%2F..%2F..%2Fimages%2Fprune/restart",
		"x?t=0&y":              "/containers/x%3Ft=0&y/restart",
		"a b#c%2e":             "/containers/a%20b%23c%252e/restart",
		"edge_1.x-y":           "/containers/edge_1.x-y/restart",
	} {
		if got, err := dockerhost.ContainerPath(name, "/restart"); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"", ".", ".."} {
		f := newFake(nil)
		var logs logged
		if control(map[string]string{"DOCKER_HOST": overTCP(t, f), "TRAEFIK_CONTAINER": name}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) == nil {
			t.Errorf("%q restarted", name)
		}
		if len(f.requests()) != 1 {
			t.Errorf("%q: %v", name, f.requests())
		}
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	hits := 0
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++; w.Write([]byte(`{"ApiVersion":"1.44"}`)) }))
	defer other.Close()
	f := newFake(map[string]func(http.ResponseWriter, *http.Request){versionURL: func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}})
	var logs logged
	if control(map[string]string{"DOCKER_HOST": overTCP(t, f)}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) == nil || hits != 0 {
		t.Fatalf("redirect followed %d times", hits)
	}
}

func TestLargeAnswersAreCut(t *testing.T) {
	f := newFake(map[string]func(http.ResponseWriter, *http.Request){versionURL: say(200, `{"ApiVersion":"1.44","x":"`+strings.Repeat("a", maxVersionBody)+`"}`)})
	d := control(map[string]string{"DOCKER_HOST": overTCP(t, f)})
	if _, err := d.connect(context.Background()); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("%v", err)
	}
}

func TestProxyTooOpenIsKeptAndOnlyAskedInProxyMode(t *testing.T) {
	list := map[string]func(http.ResponseWriter, *http.Request){listURL: say(200, `[]`)}
	open, closed := newFake(list), newFake(nil)
	now := time.Unix(1000, 0)
	ctl := control(map[string]string{"DOCKER_HOST": overTCP(t, open)})
	ctl.Clock = func() time.Time { return now }
	for range 3 {
		if !ctl.ProxyTooOpen(context.Background()) {
			t.Fatal("an open proxy is not reported")
		}
	}
	if got := joined(open.requests()); got != versionURL+"\n"+listURL+"?limit=1&all=0&size=0&trunc_cmd=0" {
		t.Fatalf("asked\n%s", got)
	}
	now = now.Add(openProxyTTL)
	ctl.ProxyTooOpen(context.Background())
	if len(open.requests()) != 4 {
		t.Fatal("the answer is kept for ever")
	}
	if control(map[string]string{"DOCKER_HOST": overTCP(t, closed)}).ProxyTooOpen(context.Background()) {
		t.Fatal("a closed proxy is reported")
	}
	odd := newFake(map[string]func(http.ResponseWriter, *http.Request){listURL: say(200, `<html>`)})
	if control(map[string]string{"DOCKER_HOST": overTCP(t, odd)}).ProxyTooOpen(context.Background()) {
		t.Fatal("a page counted as a container list")
	}
	quiet := newFake(list)
	for _, env := range []map[string]string{
		{"DOCKER_HOST": overTCP(t, quiet), "RESTART_METHOD": "socket"},
		{"DOCKER_HOST": overTCP(t, quiet), "RESTART_METHOD": ""},
		{"DOCKER_HOST": overSocket(t, quiet)},
		{},
	} {
		if control(env).ProxyTooOpen(context.Background()) || len(quiet.requests()) != 0 {
			t.Errorf("%v: asked %v", env, quiet.requests())
		}
	}
}

func TestContainerFound(t *testing.T) {
	for _, c := range []struct {
		name    string
		version int
		inspect int
		body    string
		want    bool
	}{{"there", 200, 200, `{}`, true}, {"refused", 200, 403, ``, true}, {"version refused", 403, 200, ``, true},
		{"missing", 200, 404, ``, false}, {"broken", 200, 500, ``, false}, {"page", 200, 200, `<html>`, false}} {
		f := newFake(map[string]func(http.ResponseWriter, *http.Request){inspectURL: say(c.inspect, c.body)})
		if c.version != 200 {
			f.answers[versionURL] = say(c.version, "")
		}
		if got := control(map[string]string{"DOCKER_HOST": overTCP(t, f)}).ContainerFound(context.Background()); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestSignalFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "restart.sig")
	var logs logged
	env := map[string]string{"RESTART_METHOD": "Poison-Pill", "SIGNAL_FILE_PATH": path}
	for range 2 {
		if got := control(env).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")); got != nil {
			t.Fatalf("%+v %s", got, logs.text())
		}
		if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
			t.Fatalf("%q %v", b, err)
		}
		os.WriteFile(path, []byte("old"), 0o600)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	kept, link := filepath.Join(dir, "kept"), filepath.Join(dir, "link")
	os.WriteFile(kept, []byte("kept"), 0o600)
	os.Symlink(kept, link)
	defer func() {
		if b, _ := os.ReadFile(kept); string(b) != "kept" {
			t.Errorf("the file behind a link holds %q", b)
		}
	}()
	for _, bad := range []string{"restart.sig", "", dir, fifo, link, filepath.Join(path, "x")} {
		env["SIGNAL_FILE_PATH"] = bad
		done := make(chan *i18n.Spec, 1)
		go func() { done <- control(env).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR")) }()
		select {
		case got := <-done:
			if got == nil {
				t.Errorf("%q written", bad)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%q blocks", bad)
		}
	}
}

func TestUnknownMethod(t *testing.T) {
	var logs logged
	got := control(map[string]string{"RESTART_METHOD": "Magic"}).Restart(context.Background(), logs.at("INFO"), logs.at("ERROR"))
	if got == nil || i18n.Render(got, i18n.Null) != "Unknown RESTART_METHOD: 'magic'" {
		t.Fatalf("%+v", got)
	}
}
