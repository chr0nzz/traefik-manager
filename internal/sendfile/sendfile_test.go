package sendfile

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

type vector struct {
	Path     string            `json:"path"`
	Content  string            `json:"content"`
	Sec      int64             `json:"sec"`
	Nsec     int64             `json:"nsec"`
	Headers  map[string]string `json:"headers"`
	Method   string            `json:"method"`
	MaxAge   int               `json:"max_age"`
	Mimetype string            `json:"mimetype"`
	Status   int               `json:"status"`
	Body     string            `json:"body"`
	Resp     map[string]string `json:"resp"`
}

func latin1(s string) []byte {
	out := []byte{}
	for _, r := range s {
		out = append(out, byte(r))
	}
	return out
}

func TestAnswersLikeWerkzeug(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "sendfile.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Now   float64  `json:"now"`
		Cases []vector `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(0, int64(v.Now*1e9))
	names := []string{"Content-Disposition", "Last-Modified", "Cache-Control", "Expires", "ETag", "Accept-Ranges", "Content-Range"}
	compared := 0
	for i, c := range v.Cases {
		r := httptest.NewRequest(c.Method, "/f", nil)
		for k, val := range c.Headers {
			r.Header.Set(k, val)
		}
		ctype := c.Mimetype
		if ctype == "text/html" {
			ctype += "; charset=utf-8"
		}
		got := Answer(r, File{Path: c.Path, Type: ctype, Body: latin1(c.Content), ModTime: time.Unix(c.Sec, c.Nsec)}, c.MaxAge, now)
		compared++
		if got.Status != c.Status || got.Ctype != c.Resp["Content-Type"] {
			t.Errorf("%d %s %v: %d %q, want %d %q", i, c.Method, c.Headers, got.Status, got.Ctype, c.Status, c.Resp["Content-Type"])
		}
		if c.Method != http.MethodHead && string(got.Body) != string(latin1(c.Body)) {
			t.Errorf("%d %v: body %q, want %q", i, c.Headers, got.Body, c.Body)
		}
		if want, has := c.Resp["Content-Length"]; has && strconv.Itoa(len(got.Body)) != want {
			t.Errorf("%d %s %v: length %d, want %s", i, c.Method, c.Headers, len(got.Body), want)
		}
		for _, n := range names {
			if g := got.Header.Get(n); g != c.Resp[n] {
				t.Errorf("%d %v: %s %q, want %q", i, c.Headers, n, g, c.Resp[n])
			}
		}
	}
	if compared < 2500 {
		t.Fatalf("only %d cases compared", compared)
	}
}

func TestRepeatedHeadersAreJoinedLikeWSGI(t *testing.T) {
	f := File{Path: "/a/b.png", Type: "image/png", Body: []byte("0123456789"), ModTime: time.Unix(1766000000, 0)}
	r := httptest.NewRequest("GET", "/f", nil)
	first := Answer(r, f, NoMaxAge, time.Now())
	r.Header["If-None-Match"] = []string{`"x"`, first.Header.Get("Etag")}
	if got := Answer(r, f, NoMaxAge, time.Now()); got.Status != 304 {
		t.Fatal(got.Status)
	}
	r = httptest.NewRequest("GET", "/f", nil)
	r.Header["Range"] = []string{"bytes=0-1", "bytes=2-3"}
	if got := Answer(r, f, NoMaxAge, time.Now()); got.Status != 416 {
		t.Fatalf("two Range headers: %d", got.Status)
	}
}

func TestOpenTakesRegularFilesOnly(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.png")
	os.WriteFile(real, []byte("12345"), 0o600)
	link := filepath.Join(dir, "link.png")
	os.Symlink(real, link)
	fifo := filepath.Join(dir, "fifo.png")
	syscall.Mkfifo(fifo, 0o600)
	os.Mkdir(filepath.Join(dir, "dir.png"), 0o700)
	if f, err := Open(real, 5, "image/png"); err != nil || string(f.Body) != "12345" || f.ModTime.IsZero() || f.Path != real {
		t.Fatalf("%+v %v", f, err)
	}
	if _, err := Open(real, 4, ""); !errors.Is(err, fileio.ErrTooLarge) {
		t.Fatalf("size limit: %v", err)
	}
	for _, name := range []string{"link.png", "fifo.png", "dir.png", "missing.png"} {
		if f, err := Open(filepath.Join(dir, name), 100, ""); err == nil {
			t.Errorf("%s opened: %q", name, f.Body)
		}
	}
	if _, err := Open(link, 100, ""); err == nil || !strings.Contains(err.Error(), "symbolic") {
		t.Errorf("link: %v", err)
	}
}
