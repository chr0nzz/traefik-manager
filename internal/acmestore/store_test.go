package acmestore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const secret = "UFJJVkFURS1LRVk="

func storeText(t *testing.T, mains ...string) []byte {
	t.Helper()
	certs := []any{}
	for _, m := range mains {
		certs = append(certs, map[string]any{"domain": map[string]any{"main": m}, "certificate": "C", "key": secret, "Store": "default"})
	}
	b, err := json.MarshalIndent(map[string]any{"le": map[string]any{"Account": map[string]any{"PrivateKey": secret}, "Certificates": certs}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newStore(t *testing.T, mains ...string) (*Store, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "le", "acme.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, storeText(t, mains...), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	return &Store{BackupDir: filepath.Join(dir, "backups"), Warn: log.New(&logs, "W ", 0), Error: log.New(&logs, "E ", 0)}, path, &logs
}

func mainsOf(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]struct {
		Account      map[string]string
		Certificates []struct {
			Domain struct{ Main string }
			Key    string
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("the store is not JSON any more: %v", err)
	}
	if v["le"].Account["PrivateKey"] != secret {
		t.Fatal("the ACME account changed")
	}
	var out []string
	for _, c := range v["le"].Certificates {
		if c.Key != secret {
			t.Fatal("a kept certificate lost its key")
		}
		out = append(out, c.Domain.Main)
	}
	return strings.Join(out, " ")
}

func backups(t *testing.T, s *Store) []string {
	t.Helper()
	l, _ := filepath.Glob(filepath.Join(s.BackupDir, "*.bak"))
	return l
}

func want(mains ...string) []Wanted {
	var out []Wanted
	for _, m := range mains {
		out = append(out, Wanted{"le", m})
	}
	return out
}

func asError(t *testing.T, err error, status int, text string) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("%v is not a store error", err)
	}
	if e.Status != status || !strings.Contains(e.Error(), text) {
		t.Fatalf("%d %q, want %d %q", e.Status, e.Error(), status, text)
	}
	return e
}

func TestRemoveKeepsFileModeAndBackup(t *testing.T) {
	s, path, logs := newStore(t, "a", "b", "a", "c")
	raw, _ := os.ReadFile(path)
	before, _ := os.Stat(path)
	n, saved, err := s.RemoveMany([]string{path}, want("a"))
	if err != nil || n != 2 || mainsOf(t, path) != "b c" {
		t.Fatalf("%d %v %s", n, err, mainsOf(t, path))
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) || after.Mode().Perm() != 0o600 {
		t.Fatalf("the file was replaced or has mode %o", after.Mode().Perm())
	}
	kept, _ := os.ReadFile(saved)
	st, _ := os.Stat(saved)
	if !bytes.Equal(kept, raw) || st.Mode().Perm() != 0o600 || len(backups(t, s)) != 1 {
		t.Fatalf("backup %s mode %o, %d files", saved, st.Mode().Perm(), len(backups(t, s)))
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("files left beside the store: %v", entries)
	}
	if logs.Len() != 0 {
		t.Fatalf("logs %q", logs)
	}
}

func TestBackupIsPrivateFromTheStart(t *testing.T) {
	s, path, _ := newStore(t, "a")
	seen := 0
	s.write = func(f *os.File, p []byte) (int, error) {
		if strings.HasSuffix(f.Name(), ".bak") {
			if st, _ := f.Stat(); st.Mode().Perm() != 0o600 {
				t.Errorf("backup has mode %o while it is written", st.Mode().Perm())
			}
			seen++
		}
		return f.Write(p)
	}
	if _, _, err := s.RemoveMany([]string{path}, want("a")); err != nil || seen == 0 {
		t.Fatalf("%v, %d writes", err, seen)
	}
	calls := 0
	s.write = func(f *os.File, p []byte) (int, error) {
		calls++
		f.Write(p[:1])
		return 0, syscall.ENOSPC
	}
	if _, err := s.Backup(path, []byte("{}"), "cut"); err == nil {
		t.Fatal("a cut backup counted")
	}
	if l, _ := filepath.Glob(filepath.Join(s.BackupDir, "cut.*")); len(l) != 0 {
		t.Fatalf("a cut backup was left: %v", l)
	}
}

func TestLooseModeIsTightened(t *testing.T) {
	s, path, logs := newStore(t, "a", "b")
	os.Chmod(path, 0o644)
	if _, _, err := s.RemoveMany([]string{path}, want("a")); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 || !strings.Contains(logs.String(), "acme.json had mode 644, tightening it to 600") {
		t.Fatalf("mode %o logs %q", st.Mode().Perm(), logs)
	}
}

func TestNothingMatchesNothingWritten(t *testing.T) {
	s, path, _ := newStore(t, "a")
	raw, _ := os.ReadFile(path)
	n, saved, err := s.RemoveMany([]string{path}, []Wanted{{"le", "x"}, {"other", "a"}})
	now, _ := os.ReadFile(path)
	if n != 0 || saved != "" || err != nil || !bytes.Equal(raw, now) || len(backups(t, s)) != 0 {
		t.Fatalf("%d %q %v", n, saved, err)
	}
}

func TestShortWritesAreFinished(t *testing.T) {
	s, path, _ := newStore(t, "a", "b", "c")
	s.write = func(f *os.File, p []byte) (int, error) { return f.Write(p[:min(len(p), 7)]) }
	if _, _, err := s.RemoveMany([]string{path}, want("b")); err != nil || mainsOf(t, path) != "a c" {
		t.Fatalf("%v", err)
	}
	s.write = func(f *os.File, p []byte) (int, error) { return 0, nil }
	if _, _, err := s.RemoveMany([]string{path}, want("a")); err == nil || mainsOf(t, path) != "a c" || len(backups(t, s)) != 1 {
		t.Fatalf("no progress: %v, %d backups", err, len(backups(t, s)))
	}
}

func TestCutOffBeforeTheTruncateStillParses(t *testing.T) {
	s, path, _ := newStore(t, "a", "b", "c")
	seen := ""
	s.truncate = func(f *os.File, n int64) error {
		if seen == "" {
			seen = mainsOf(t, path)
		}
		return f.Truncate(n)
	}
	if _, _, err := s.RemoveMany([]string{path}, want("a", "b")); err != nil || seen != "c" {
		t.Fatalf("%v, before the truncate the store holds %q", err, seen)
	}
}

func TestFailedWritePutsTheStoreBack(t *testing.T) {
	for name, stage := range map[string]func(s *Store, path string){
		"write": func(s *Store, path string) {
			calls := 0
			s.write = func(f *os.File, p []byte) (int, error) {
				if f.Name() != path {
					return f.Write(p)
				}
				if calls++; calls == 1 {
					n, _ := f.Write(p[:len(p)/2])
					return n, nil
				}
				if calls == 2 {
					return 0, syscall.ENOSPC
				}
				return f.Write(p)
			}
		},
		"truncate": func(s *Store, path string) {
			calls := 0
			s.truncate = func(f *os.File, n int64) error {
				if calls++; calls == 1 {
					return syscall.EIO
				}
				return f.Truncate(n)
			}
		},
	} {
		s, path, _ := newStore(t, "a", "b")
		raw, _ := os.ReadFile(path)
		stage(s, path)
		_, _, err := s.RemoveMany([]string{path}, want("a"))
		now, _ := os.ReadFile(path)
		if err == nil || !bytes.Equal(raw, now) {
			t.Errorf("%s: %v, store restored %v", name, err, bytes.Equal(raw, now))
		}
	}
}

func TestReadBack(t *testing.T) {
	s, path, _ := newStore(t, "a", "b")
	raw, _ := os.ReadFile(path)
	done := false
	s.afterWrite = func(p string) {
		if !done {
			done = true
			os.WriteFile(p, []byte("{\"le\": garbage"), 0o600)
		}
	}
	_, _, err := s.RemoveMany([]string{path}, want("a"))
	asError(t, err, 500, "did not read back as valid JSON after writing, the previous copy was put back")
	if now, _ := os.ReadFile(path); !bytes.Equal(now, raw) {
		t.Fatal("the previous copy was not put back")
	}
	s, path, _ = newStore(t, "a", "b")
	s.afterWrite = func(p string) { os.WriteFile(p, storeText(t, "a", "renewed"), 0o600) }
	_, _, err = s.RemoveMany([]string{path}, want("a"))
	asError(t, err, 409, "was rewritten by something else while it was being saved. Try again.")
	if mainsOf(t, path) != "a renewed" {
		t.Fatal("a store Traefik wrote was overwritten")
	}
	s, path, _ = newStore(t, "a", "b")
	s.afterWrite = func(p string) { os.Remove(p) }
	_, _, err = s.RemoveMany([]string{path}, want("a"))
	asError(t, err, 500, "Could not read acme.json back after writing: [Errno 2] No such file or directory")
}

func TestStoreThatChangesIsPlannedAgain(t *testing.T) {
	s, path, _ := newStore(t, "a", "b")
	calls := 0
	s.beforeWrite = func(p string) {
		if calls++; calls == 1 {
			os.WriteFile(p, storeText(t, "a", "b", "new"), 0o600)
		}
	}
	n, _, err := s.RemoveMany([]string{path}, want("a"))
	if err != nil || n != 1 || mainsOf(t, path) != "b new" || calls != 2 {
		t.Fatalf("%d %v %s", n, err, mainsOf(t, path))
	}
	s, path, _ = newStore(t, "a")
	calls = 0
	s.beforeWrite = func(p string) {
		calls++
		os.WriteFile(p, storeText(t, "a", fmt.Sprint("n", calls)), 0o600)
	}
	_, _, err = s.RemoveMany([]string{path}, want("a"))
	asError(t, err, 409, "acme.json changed while it was being edited, most likely Traefik renewing a certificate. Nothing was written, try again.")
	if calls != 3 || mainsOf(t, path) != "a n3" || len(backups(t, s)) != 0 {
		t.Fatalf("%d tries, %s, %d backups", calls, mainsOf(t, path), len(backups(t, s)))
	}
}

func TestBackupsOfOneSecondAreBothKept(t *testing.T) {
	s, path, _ := newStore(t, "a", "b", "c")
	now := time.Date(2026, 5, 1, 10, 0, 0, 0, time.Local)
	s.Now = func() time.Time { return now }
	slept := time.Duration(0)
	s.sleep = func(d time.Duration) { slept += d; now = now.Add(d) }
	for _, m := range []string{"a", "b"} {
		if _, _, err := s.RemoveMany([]string{path}, want(m)); err != nil {
			t.Fatal(err)
		}
	}
	l := backups(t, s)
	if len(l) != 2 || filepath.Base(l[0]) != "acme.json.20260501_100000.bak" || slept != 1010*time.Millisecond {
		t.Fatalf("%v after %v", l, slept)
	}
	s.sleep = func(time.Duration) {}
	raw, _ := os.ReadFile(path)
	_, _, err := s.RemoveMany([]string{path}, want("c"))
	asError(t, err, 500, "Could not create a unique backup of acme.json, nothing was changed")
	if kept, _ := os.ReadFile(path); !bytes.Equal(kept, raw) || len(backups(t, s)) != 2 {
		t.Fatal("written without a backup")
	}
}

func TestNoBackupNoWrite(t *testing.T) {
	s, path, _ := newStore(t, "a")
	raw, _ := os.ReadFile(path)
	os.WriteFile(s.BackupDir, nil, 0o600)
	_, _, err := s.RemoveMany([]string{path}, want("a"))
	if now, _ := os.ReadFile(path); err == nil || !bytes.Equal(raw, now) {
		t.Fatalf("%v", err)
	}
	s, path, _ = newStore(t, "a")
	raw, _ = os.ReadFile(path)
	planted := filepath.Join(filepath.Dir(path), "victim")
	os.MkdirAll(s.BackupDir, 0o755)
	s.Now = func() time.Time { return time.Date(2026, 5, 1, 10, 0, 0, 0, time.Local) }
	s.sleep = func(time.Duration) {}
	os.Symlink(planted, filepath.Join(s.BackupDir, "acme.json.20260501_100000.bak"))
	_, _, err = s.RemoveMany([]string{path}, want("a"))
	if _, serr := os.Stat(planted); err == nil || serr == nil {
		t.Fatal("a backup was written through a planted link")
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(raw, now) {
		t.Fatal("written without a backup")
	}
}

func second(t *testing.T, s *Store, first string, raw []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(filepath.Dir(filepath.Dir(first)), "dns", "acme.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, raw, 0o600)
	os.Chmod(path, mode)
	return path
}

func TestTwoStores(t *testing.T) {
	for name, c := range map[string]struct {
		raw    []byte
		mode   os.FileMode
		status int
		text   string
	}{
		"broken":    {[]byte("{"), 0o600, 500, "acme.json is not valid JSON, nothing was changed"},
		"read only": {storeText(t, "a"), 0o400, 403, "acme.json is mounted read only, nothing was changed"},
		"list":      {[]byte("[]"), 0o600, 500, "does not hold a resolver map"},
		"bytes":     {[]byte("\xff\xfe"), 0o600, 500, "is not valid UTF-8"},
	} {
		s, path, _ := newStore(t, "a", "b")
		raw, _ := os.ReadFile(path)
		_, _, err := s.RemoveMany([]string{path, second(t, s, path, c.raw, c.mode)}, want("a"))
		asError(t, err, c.status, c.text)
		if now, _ := os.ReadFile(path); !bytes.Equal(raw, now) || len(backups(t, s)) != 0 {
			t.Errorf("%s: the first store was changed", name)
		}
	}
	s, path, _ := newStore(t, "a", "b")
	other := second(t, s, path, storeText(t, "a", "c"), 0o600)
	n, _, err := s.RemoveMany([]string{path, other}, want("a"))
	if err != nil || n != 2 || mainsOf(t, path) != "b" || mainsOf(t, other) != "c" {
		t.Fatalf("%d %v", n, err)
	}
	l := backups(t, s)
	if len(l) != 2 || !strings.HasPrefix(filepath.Base(l[0]), "dns-acme.json.") || !strings.HasPrefix(filepath.Base(l[1]), "le-acme.json.") {
		t.Fatalf("%v", l)
	}
}

func TestPartialRemovalSaysWhatHappened(t *testing.T) {
	s, path, _ := newStore(t, "a", "a", "b")
	other := second(t, s, path, storeText(t, "a"), 0o600)
	s.beforeWrite = func(p string) {
		if p == other {
			os.WriteFile(p, []byte("{"), 0o600)
		}
	}
	_, _, err := s.RemoveMany([]string{path, other}, want("a"))
	e := asError(t, err, 500, "Removed 2 certificates, then stopped at acme.json: acme.json is not valid JSON")
	if !e.Partial || e.Removed != 2 || !strings.Contains(e.Backup, "le-acme.json.") || mainsOf(t, path) != "b" {
		t.Fatalf("%+v", e)
	}
	s, path, _ = newStore(t, "a", "b")
	other = second(t, s, path, storeText(t, "a"), 0o600)
	s.write = func(f *os.File, p []byte) (int, error) {
		if f.Name() == other {
			return 0, syscall.EIO
		}
		return f.Write(p)
	}
	_, _, err = s.RemoveMany([]string{path, other}, want("a"))
	asError(t, err, 500, "Removed 1 certificate, then stopped at acme.json: [Errno 5] Input/output error")
}

func TestErrorsNeverHoldStoreContent(t *testing.T) {
	good := string(storeText(t, "a"))
	for _, raw := range []string{good[:len(good)-2], good + good, strings.Replace(good, `"C"`, `"\x"`, 1), "\"" + secret + "\"", good + "\xff"} {
		s, path, logs := newStore(t, "a")
		os.WriteFile(path, []byte(raw), 0o600)
		_, _, err := s.RemoveMany([]string{path}, want("a"))
		if err == nil || strings.Contains(err.Error()+logs.String(), secret) {
			t.Errorf("%v", err)
		}
		l := List([]string{path}, func(p string) string { return p }, log.New(io.Discard, "", 0))
		if len(l.Errors) != 1 || strings.Contains(l.Errors[0], secret) {
			t.Errorf("%v", l.Errors)
		}
	}
}

func TestSimultaneousRemovalsBothLand(t *testing.T) {
	var mains []string
	for i := range 12 {
		mains = append(mains, fmt.Sprint("d", i))
	}
	s, path, _ := newStore(t, append(mains, "keep")...)
	n := 0
	s.Now = func() time.Time { n++; return time.Unix(int64(1_700_000_000+n), 0) }
	var wg sync.WaitGroup
	for _, m := range mains {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := s.RemoveMany([]string{path}, want(m)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if mainsOf(t, path) != "keep" || len(backups(t, s)) != 12 {
		t.Fatalf("%s, %d backups", mainsOf(t, path), len(backups(t, s)))
	}
}

func TestTheLockIsV1s(t *testing.T) {
	py := os.Getenv("TM_PYTHON")
	if py == "" {
		py = "python3"
	}
	if _, err := exec.LookPath(py); err != nil {
		if os.Getenv("TM_PYTHON") != "" {
			t.Fatal(err)
		}
		t.Skip("python3 not available")
	}
	s, path, _ := newStore(t, "a", "b")
	os.MkdirAll(s.BackupDir, 0o755)
	tools, _ := filepath.Abs(filepath.Join("..", "..", "contract", "tools"))
	cmd := exec.Command(py, "-c", `
import os, sys, time
sys.path.insert(0, sys.argv[1])
import host_v1
host_v1.use()
from core import locks
with locks.file_lock(os.path.join(sys.argv[2], '.acme-store')):
    print('held', flush=True)
    time.sleep(0.6)
    print(os.path.getsize(sys.argv[3]), flush=True)
`, tools, s.BackupDir, path)
	cmd.Env = append(os.Environ(), "SETTINGS_PATH="+filepath.Join(s.BackupDir, "manager.yml"), "DOCKER_HOST=tcp://127.0.0.1:1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	held := make([]byte, 5)
	if _, err := io.ReadFull(out, held); err != nil || string(held) != "held\n" {
		t.Fatalf("%q %v", held, err)
	}
	before, _ := os.Stat(path)
	if _, _, err := s.RemoveMany([]string{path}, want("a")); err != nil {
		t.Fatal(err)
	}
	size, _ := io.ReadAll(out)
	cmd.Wait()
	if strings.TrimSpace(string(size)) != fmt.Sprint(before.Size()) {
		t.Fatal("the store was changed while v1 held its lock")
	}
}

func TestTraefikWritingAtTheSameTime(t *testing.T) {
	s, path, _ := newStore(t, "a", "b")
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(300 * time.Microsecond):
				raw, err := os.ReadFile(path)
				if err == nil && json.Valid(raw) && len(bytes.TrimSpace(raw)) > 0 {
					tmp := path + ".traefik"
					os.WriteFile(tmp, raw, 0o600)
					os.Rename(tmp, path)
				}
			}
		}
	}()
	n := 0
	s.Now = func() time.Time { n++; return time.Unix(int64(1_700_000_000+n), 0) }
	for range 40 {
		_, _, err := s.RemoveMany([]string{path}, want("a"))
		var e *Error
		if err != nil && (!errors.As(err, &e) || e.Status != 409) {
			t.Errorf("%v", err)
		}
		if raw, err := os.ReadFile(path); err != nil || isJSON(raw) == false {
			t.Fatalf("broken store: %v", err)
		}
	}
	close(stop)
	wg.Wait()
	mainsOf(t, path)
}

func TestSpecialAndLargeFiles(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo.json")
	syscall.Mkfifo(fifo, 0o600)
	os.WriteFile(filepath.Join(dir, "b.json"), storeText(t, "a"), 0o600)
	os.WriteFile(filepath.Join(dir, "a.JSON"), nil, 0o600)
	os.Mkdir(filepath.Join(dir, "d.json"), 0o700)
	files := Files(dir+", ,"+fifo+","+fifo, nil)
	if len(files) != 2 || files[0] != filepath.Join(dir, "b.json") || files[1] != fifo {
		t.Fatalf("%v", files)
	}
	if got := Files("acme.json", nil); len(got) != 1 || got[0] != "acme.json" {
		t.Fatalf("a relative path: %v", got)
	}
	problem := func(path string) string {
		l := List([]string{path}, func(p string) string { return p }, log.New(io.Discard, "", 0))
		if len(l.Certs) > 0 {
			t.Errorf("%s shows certificates", path)
		}
		return strings.Join(l.Errors, " | ")
	}
	s, _, _ := newStore(t, "a")
	done := make(chan error, 2)
	go func() {
		if got := problem(fifo); got != "fifo.json: it is not a regular file" {
			done <- errors.New(got)
		}
		_, _, err := s.RemoveMany([]string{fifo}, want("a"))
		if err == nil {
			done <- errors.New("removed from a FIFO")
		}
		done <- s.WriteInPlace(fifo, []byte("{}"), nil)
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "no such device") && !strings.Contains(err.Error(), "regular") {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a FIFO blocks")
	}
	deep := filepath.Join(dir, "deep.json")
	os.WriteFile(deep, []byte(strings.Repeat("[", 5000)), 0o600)
	if got := problem(deep); got != "deep.json: the file is nested too deeply" {
		t.Fatal(got)
	}
	big := filepath.Join(dir, "big.json")
	f, _ := os.Create(big)
	f.Truncate(MaxStoreBytes + 1)
	f.Close()
	if got := problem(big); got != "big.json: it is too large to be shown" || !TooLarge(big) {
		t.Fatal(got)
	}
	if _, err := s.Snapshot(big); err == nil {
		t.Fatal("a store over the cap was read")
	}
	link := filepath.Join(dir, "link.json")
	os.Symlink(filepath.Join(dir, "b.json"), link)
	if err := s.WriteInPlace(link, []byte("{}"), nil); err == nil {
		t.Fatal("written through a link")
	}
	if cert, ok := FileCert(fifo); cert != nil || !ok {
		t.Fatal("a FIFO certificate was read")
	}
	if cert, ok := FileCert("/dev/zero"); cert != nil || !ok {
		t.Fatal("a device was read as a certificate")
	}
}

func TestReplacePutsTheOldStoreBackWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "acme.json")
	os.WriteFile(path, []byte(`{"le": {"old": 1}}`), 0o600)
	failed := false
	s := &Store{BackupDir: filepath.Join(dir, "backups"), truncate: func(f *os.File, n int64) error {
		if !failed {
			failed = true
			return errors.New("disk full")
		}
		return f.Truncate(n)
	}}
	if err := s.Replace(path, []byte(`{"le": {"new": "longer than the old store"}}`), "acme.json"); err == nil {
		t.Fatal("no error")
	}
	if got, _ := os.ReadFile(path); string(got) != `{"le": {"old": 1}}` {
		t.Errorf("store %q", got)
	}
	if left, _ := filepath.Glob(dir + "/backups/acme.json.*.bak"); len(left) != 1 {
		t.Errorf("backups %q", left)
	}
}
