package launcher

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticFilesAndPlainErrorsComeFromGo(t *testing.T) {
	front, _, _ := handOffFront(t, "setup_complete: true\nauth_enabled: true\npassword_hash: x\notp_enabled: false\n")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	send := func(method, path string) (*http.Response, string) {
		req, _ := http.NewRequest(method, front.URL+path, nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	css, err := os.ReadFile(filepath.Join("..", "..", "static", "css", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := send("GET", "/static/css/app.css"); resp.StatusCode != 200 || body != string(css) {
		t.Fatalf("%d, %d bytes", resp.StatusCode, len(body))
	}
	for _, c := range []struct {
		method, path string
		status       int
	}{{"GET", "/nope", 404}, {"DELETE", "/save", 405}, {"GET", "/api//settings", 308}, {"OPTIONS", "/save", 200}, {"GET", "/static/../app.py", 404}} {
		if resp, body := send(c.method, c.path); resp.StatusCode != c.status || strings.Contains(body, "python") {
			t.Errorf("%s %s: %d %q", c.method, c.path, resp.StatusCode, body)
		}
	}
}
