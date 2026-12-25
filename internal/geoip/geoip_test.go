package geoip

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type vector struct {
	File  *string              `json:"file"`
	Pad   int                  `json:"pad"`
	Opens bool                 `json:"opens"`
	Found map[string][]*string `json:"found"`
}

func databases(t *testing.T) (map[string]vector, map[string][]byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "databases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]vector
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for name, x := range v {
		if x.File != nil {
			files[name], _ = base64.StdEncoding.DecodeString(*x.File)
		}
	}
	for name, x := range v {
		if x.Pad > 0 {
			b := append([]byte(nil), files["good"]...)
			if name == "marker-only" {
				b = append([]byte(nil), marker...)
			}
			files[name] = append(b, make([]byte, x.Pad-len(b))...)
		}
	}
	return v, files
}

func put(t *testing.T, b []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db.mmdb")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDatabasesLikeV1(t *testing.T) {
	vectors, files := databases(t)
	for name, v := range vectors {
		path := put(t, files[name])
		var d Database
		r, err := d.Open(path)
		if (err == nil) != v.Opens || (Check(path) == nil) != v.Opens {
			t.Errorf("%s: %v, v1 opens %v", name, err, v.Opens)
			continue
		}
		for ip, want := range v.Found {
			if loose(ip) {
				continue
			}
			got := Lookup(r, ip)
			if (got == nil) != (want == nil) || (got != nil && (got.Code != *want[0] || got.Name != *want[1])) {
				t.Errorf("%s %q: %+v, v1 %v", name, ip, got, want)
			}
		}
	}
}

func TestLooseAddresses(t *testing.T) {
	for ip, want := range map[string]bool{"8.8.8.8": false, "2001:db8::1": false, "::ffff:8.8.8.8": false, "x": false, "None": false, "1.2.3.4.5": false,
		"10.0.0.1:80": false, "134744072": true, "0x8.8.8.8": true, "08.8.8.8": true, "8.8": true, "fe80::1%eth0": true} {
		if loose(ip) != want {
			t.Errorf("%s: %v", ip, !want)
		}
	}
}

func TestSpecialFilesAreNotDatabases(t *testing.T) {
	dir := t.TempDir()
	pipe := filepath.Join(dir, "pipe")
	syscall.Mkfifo(pipe, 0o600)
	huge := filepath.Join(dir, "huge")
	f, _ := os.Create(huge)
	f.Truncate(MaxUnpacked + 1)
	_, files := databases(t)
	f.WriteAt(files["good"], MaxUnpacked+1-int64(len(files["good"])))
	f.Close()
	start := time.Now()
	for _, path := range []string{pipe, huge, dir, filepath.Join(dir, "missing")} {
		if err := Check(path); err == nil || (path == huge && err != errNotDatabase) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestReaderFollowsTheFile(t *testing.T) {
	_, files := databases(t)
	path := put(t, files["good"])
	var d Database
	one, _ := d.Open(path)
	if two, _ := d.Open(path); one == nil || two != one {
		t.Error("read again without a change")
	}
	os.WriteFile(path+".new", files["tiny"], 0o600)
	os.Rename(path+".new", path)
	r, err := d.Open(path)
	if err != nil || Lookup(r, "1.1.1.1") != nil || Lookup(r, "8.8.8.8") == nil {
		t.Errorf("old database still used: %v", err)
	}
	if Lookup(one, "1.1.1.1") == nil {
		t.Error("a lookup that started before the change fails")
	}
	os.Remove(path)
	if r, err := d.Open(path); r != nil || err != nil {
		t.Error(r, err)
	}
}

func TestAddressesAreCapped(t *testing.T) {
	got := Addresses([]any{" 1.1.1.1 ", "1.1.1.1", "", nil, int64(5), "2.2.2.2", "3.3.3.3"}, 4)
	if want := []string{"1.1.1.1", "None", "5", "2.2.2.2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
}

type fakeDownload struct {
	answers map[string]func(func(*reach.Response, io.Reader) error) error
	asked   []string
	ctx     context.Context
}

func (f *fakeDownload) Get(context.Context, string) (*reach.Response, error) {
	return nil, errors.New("not used")
}
func (f *fakeDownload) Stream(ctx context.Context, r *reach.Request, read func(*reach.Response, io.Reader) error) error {
	f.ctx = ctx
	month := strings.TrimSuffix(strings.TrimPrefix(r.URL, "https://download.db-ip.com/free/dbip-country-lite-"), ".mmdb.gz")
	f.asked = append(f.asked, month)
	return f.answers[month](read)
}

func packed(b []byte) []byte {
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	w.Write(b)
	w.Close()
	return out.Bytes()
}

func body(b []byte) func(func(*reach.Response, io.Reader) error) error {
	return func(read func(*reach.Response, io.Reader) error) error {
		return read(&reach.Response{Status: 200}, bytes.NewReader(b))
	}
}

func status(n int) func(func(*reach.Response, io.Reader) error) error {
	return func(read func(*reach.Response, io.Reader) error) error {
		return read(&reach.Response{Status: n}, strings.NewReader("x"))
	}
}

func fails(err error) func(func(*reach.Response, io.Reader) error) error {
	return func(func(*reach.Response, io.Reader) error) error { return err }
}

func TestUpdate(t *testing.T) {
	_, files := databases(t)
	tiny := packed(files["tiny"])
	oldMax, oldUnpacked := maxDownload, maxUnpacked
	maxDownload, maxUnpacked = 1<<20, 2<<20
	defer func() { maxDownload, maxUnpacked = oldMax, oldUnpacked }()
	noise := make([]byte, 1100<<10)
	for i := range noise {
		noise[i] = byte(i * i >> 7 * 31)
	}
	for _, c := range []struct {
		name          string
		now, previous func(func(*reach.Response, io.Reader) error) error
		answer        string
		ok            bool
	}{
		{"this month", body(tiny), nil, "2026-01", true},
		{"last month", status(404), body(tiny), "2025-12", true},
		{"after an error", fails(&reach.CredentialError{}), body(tiny), "2025-12", true},
		{"after a damaged file", body(tiny[:len(tiny)-30]), body(tiny), "2025-12", true},
		{"with bytes after the end", body(append(append([]byte{}, tiny...), "more"...)), nil, "2026-01", true},
		{"nothing there", status(500), status(404), "HTTP 404", false},
		{"cut off", status(404), body(tiny[:len(tiny)-30]), "2025-12: incomplete or damaged download", false},
		{"cut at the checksum", status(404), body(tiny[:len(tiny)-4]), "2025-12: incomplete or damaged download", false},
		{"not packed", status(404), body(files["tiny"]), "2025-12: incomplete or damaged download", false},
		{"not a database", status(404), body(packed([]byte("<html>"))), "2025-12: not a GeoIP database", false},
		{"database without addresses", status(404), body(packed(files["cut-front"])), "2025-12: not a GeoIP database", false},
		{"empty file", status(404), body(packed(nil)), "2025-12: no data", false},
		{"no bytes", status(404), body(nil), "2025-12: no data", false},
		{"large download", status(404), body(append(append([]byte{}, tiny...), noise...)), "download passed 1048576 bytes", false},
		{"large file", status(404), body(packed(make([]byte, 3<<20))), "unpacked past 2097152 bytes", false},
		{"refused", status(404), fails(&osError{}), "odd failure", false},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "sub", "db.mmdb")
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, files["good"], 0o644)
		var logs bytes.Buffer
		f := &fakeDownload{answers: map[string]func(func(*reach.Response, io.Reader) error) error{"2026-01": c.now, "2025-12": c.previous}}
		u := &Updater{Reach: &reach.Client{Getter: f}, Path: func() (string, bool) { return path, true },
			Now: func() time.Time {
				return time.Date(2026, 1, 31, 23, 0, 0, 0, time.FixedZone("x", -3600)).Add(-24 * time.Hour)
			}}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		answer, ok := u.Update(ctx, log.New(&logs, "", 0))
		if answer != c.answer || ok != c.ok || f.ctx.Err() != nil {
			t.Errorf("%s: %q %v, want %q", c.name, answer, ok, c.answer)
		}
		now, _ := os.ReadFile(path)
		if want := map[bool][]byte{true: files["tiny"], false: files["good"]}[c.ok]; !bytes.Equal(now, want) {
			t.Errorf("%s: database replaced %v, want %v", c.name, !bytes.Equal(now, files["good"]), c.ok)
		}
		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
			t.Errorf("%s: %d files left", c.name, len(entries))
		}
		if c.ok != (logs.String() == "GeoIP database updated (DB-IP "+c.answer+")\n") {
			t.Errorf("%s: %s", c.name, logs.String())
		}
	}
}

type osError struct{}

func (*osError) Error() string { return "odd failure" }

func TestUpdateChecksThePathAndLeavesOtherFiles(t *testing.T) {
	_, files := databases(t)
	dir := t.TempDir()
	f := &fakeDownload{answers: map[string]func(func(*reach.Response, io.Reader) error) error{}}
	f.answers["2026-01"], f.answers["2025-12"] = body(packed(files["tiny"])), body(packed(files["tiny"]))
	now := func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) }
	u := &Updater{Reach: &reach.Client{Getter: f}, Path: func() (string, bool) { return "", false }, Now: now}
	if answer, ok := u.Update(context.Background(), nil); ok || answer != "the database path could not be checked" {
		t.Errorf("%q %v", answer, ok)
	}
	target := filepath.Join(dir, "keep.yml")
	os.WriteFile(target, []byte("keep"), 0o600)
	path := filepath.Join(dir, "new", "db.mmdb")
	u.Path = func() (string, bool) { return path, true }
	tmpSeq.Store(0)
	os.MkdirAll(filepath.Dir(path), 0o755)
	planted := path + ".tmp." + itoa(os.Getpid()) + ".1"
	os.Symlink(target, planted)
	u.Update(context.Background(), nil)
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Error("wrote through a planted link")
	}
	if answer, ok := u.Update(context.Background(), nil); !ok {
		t.Error(answer)
	}
	if err := Check(path); err != nil {
		t.Error(err)
	}
	blocked := filepath.Join(target, "db.mmdb")
	u.Path = func() (string, bool) { return blocked, true }
	if answer, ok := u.Update(context.Background(), nil); ok || answer != "not a directory" {
		t.Errorf("%q %v", answer, ok)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestMonths(t *testing.T) {
	for now, want := range map[string]string{"2026-01-31": "2026-01 2025-12", "2026-03-31": "2026-03 2026-02", "2026-12-01": "2026-12 2026-11"} {
		d, _ := time.Parse("2006-01-02", now)
		if got := strings.Join(months(d), " "); got != want {
			t.Errorf("%s: %s", now, got)
		}
	}
}

var looseIPv4 = regexp.MustCompile(`^(0[xX][0-9a-fA-F]*|[0-9]+)(\.(0[xX][0-9a-fA-F]*|[0-9]+)){0,3}$`)

func loose(ip string) bool {
	if _, err := netip.ParseAddr(ip); err == nil {
		return strings.Contains(ip, "%")
	}
	return looseIPv4.MatchString(ip)
}
