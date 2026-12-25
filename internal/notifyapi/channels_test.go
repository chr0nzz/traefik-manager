package notifyapi

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestParallelChannelChangesAllStay(t *testing.T) {
	r := newRig(t, "notification_channels:\n- {id: c0, kind: gotify, url: 'https://g.test', token: SAVEDTOKEN1}\n- {id: gone, kind: slack}\n")
	var wg sync.WaitGroup
	do := func(method, path string, body any) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if code, v := r.do(method, "/channels"+path, body); code != 200 {
				t.Errorf("%s %s: %d %v", method, path, code, v)
			}
		}()
	}
	for i := 0; i < 20; i++ {
		do("POST", "", map[string]any{"kind": "slack", "name": fmt.Sprintf("n%d", i)})
	}
	do("PUT", "/c0", map[string]any{"name": "renamed"})
	do("PUT", "/c0", map[string]any{"digest": "daily"})
	do("PUT", "/c0", map[string]any{"enabled": false})
	do("DELETE", "/gone", nil)
	wg.Wait()
	_, v := r.do("GET", "/channels", nil)
	list := v["channels"].([]any)
	first := list[0].(map[string]any)
	if len(list) != 21 || first["name"] != "renamed" || first["digest"] != "daily" || first["enabled"] != false || first["token"] != "***" {
		t.Fatalf("%d channels, first %v", len(list), first)
	}
	if s := channelList(r.api.Settings.Load())[0]; !strings.Contains(fmt.Sprint(s), "SAVEDTOKEN1") {
		t.Fatalf("token lost: %v", s)
	}
}

func TestStoredSecretsAreEncryptedAndNeverAnswered(t *testing.T) {
	r := newRig(t, "")
	secrets := []string{"PLAINTOKEN1", "PLAINTOKEN2", "PLAINPASS12", "HOOKSECRET1"}
	w := r.raw("POST", "/channels", map[string]any{"kind": "generic", "url": "https://h.test/HOOKSECRET1", "token": secrets[0], "token2": secrets[1], "password": secrets[2]})
	all := w.Body.String() + r.raw("GET", "/channels", nil).Body.String() + r.logs.String()
	for _, s := range secrets {
		if strings.Contains(all, s) {
			t.Errorf("%s in an answer or log", s)
		}
	}
	for _, s := range secrets[:3] {
		if strings.Contains(r.file("manager.yml"), s) {
			t.Errorf("%s stored as plain text", s)
		}
	}
}

func TestSettingsThatTurnUnreadableAreNotReplaced(t *testing.T) {
	r := newRig(t, "notification_channels:\n- {id: c0, kind: slack}\n")
	broken := "auth_enabled: [\n"
	r.write("manager.yml", broken)
	if err := r.api.editChannels(func(l []any) []any { return append(l, l...) }); err == nil {
		t.Fatal("saved over an unreadable file")
	}
	if got := r.file("manager.yml"); got != broken {
		t.Fatalf("%q", got)
	}
}

func TestAChannelThatCannotBeSavedAnswers500(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	r := newRig(t, "notification_channels:\n- {id: c0, kind: slack}\n")
	r.do("PUT", "/channels/c0", map[string]any{"name": "x"})
	os.Chmod(filepath.Join(r.dir, "manager.yml"), 0o400)
	os.Chmod(r.dir, 0o500)
	defer os.Chmod(r.dir, 0o700)
	for _, c := range []struct {
		method, path string
		body         any
	}{{"POST", "", map[string]any{"kind": "slack"}}, {"PUT", "/c0", map[string]any{"name": "y"}}, {"DELETE", "/c0", nil}} {
		if code, _ := r.do(c.method, "/channels"+c.path, c.body); code != 500 {
			t.Errorf("%s: %d", c.method, code)
		}
	}
}

func TestAChannelNameStaysOnOneLogLine(t *testing.T) {
	r := newRig(t, "")
	r.do("POST", "/channels", map[string]any{"kind": "slack", "name": "a\r\n[INFO] fake\u2028x"})
	for _, line := range strings.Split(r.logs.String(), "\n") {
		if strings.HasPrefix(line, "[INFO] fake") {
			t.Fatalf("%q", r.logs.String())
		}
	}
	if !strings.Contains(r.logs.String(), "'a  [INFO] fake x' (slack) created by 127.0.0.1") {
		t.Fatalf("%q", r.logs.String())
	}
}

func refusing(t *testing.T) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	at, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("127.0.0.1:%d", at.(*syscall.SockaddrInet4).Port)
}

func TestTheChannelTestTellsWhyWithoutTheSecret(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		w.WriteHeader(401)
		fmt.Fprintf(w, "%s %s %s", q.Header.Get("X-Gotify-Key"), q.URL, b)
	}))
	r := newRig(t, "notification_channels:\n- {id: long, kind: gotify, url: '"+srv.URL+"', token: GOTIFYTOKEN1}\n- {id: down, kind: gotify, url: 'http://"+refusing(t)+"', token: GOTIFYTOKEN1}\n- {id: short, kind: gotify, url: '"+srv.URL+"', token: abc}\n")
	_, v := r.do("POST", "/channels/long/test", nil)
	if e := fmt.Sprint(v["error"]); v["ok"] != false || !strings.HasPrefix(e, "HTTP 401: *** /message") {
		t.Errorf("%v", v)
	}
	if _, v = r.do("POST", "/channels/short/test", nil); v["error"] != "HTTP 401" {
		t.Errorf("%v", v)
	}
	srv.Close()
	if _, v = r.do("POST", "/channels/down/test", nil); v["error"] != "connection refused" {
		t.Errorf("%v", v)
	}
	if strings.Contains(r.logs.String(), "GOTIFYTOKEN1") {
		t.Error("token in the log")
	}
}

func TestAChannelLoginWithoutASchemeIsHiddenAndKept(t *testing.T) {
	r := newRig(t, "notification_channels:\n- {id: g, name: g, kind: gotify, url: 'admin:LONGSECRET@push.test/g', token: GOTIFYTOKEN1}\n")
	_, v := r.do("POST", "/channels/g/test", nil)
	if v["ok"] != false || strings.Contains(fmt.Sprint(v), "LONGSECRET") || strings.Contains(fmt.Sprint(v), "admin") {
		t.Errorf("test: %v", v)
	}
	code, v := r.do("PUT", "/channels/g", map[string]any{"name": "new", "url": "***"})
	if code != 200 || strings.Contains(fmt.Sprint(v), "LONGSECRET") {
		t.Errorf("save: %d %v", code, v)
	}
	kept := channelList(r.api.Settings.Load())[0].(yamlrt.Map)
	if url, _ := kept.Get("url"); url != "admin:LONGSECRET@push.test/g" {
		t.Errorf("url is now %v", url)
	}
	if strings.Contains(r.logs.String(), "LONGSECRET") {
		t.Errorf("log: %s", r.logs)
	}
}
