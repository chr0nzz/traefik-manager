package geoip

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

type slowDownload struct {
	started chan struct{}
	free    chan struct{}
	asked   atomic.Int32
	body    []byte
	status  int
}

func (f *slowDownload) Get(context.Context, string) (*reach.Response, error) { return nil, io.EOF }

func (f *slowDownload) Stream(ctx context.Context, _ *reach.Request, read func(*reach.Response, io.Reader) error) error {
	f.asked.Add(1)
	select {
	case f.started <- struct{}{}:
	default:
	}
	select {
	case <-f.free:
	case <-ctx.Done():
		return ctx.Err()
	}
	return read(&reach.Response{Status: f.status}, strings.NewReader(string(f.body)))
}

type refreshed struct {
	month    string
	ok, told bool
}

func slow(t *testing.T, status int) (*Updater, *slowDownload, *string) {
	t.Helper()
	_, files := databases(t)
	var db []byte
	for _, b := range files {
		if usable(put(t, b)) {
			db = b
		}
	}
	if db == nil {
		t.Fatal("no usable database")
	}
	path := filepath.Join(t.TempDir(), "geo.mmdb")
	f := &slowDownload{started: make(chan struct{}, 1), free: make(chan struct{}), body: packed(db), status: status}
	return &Updater{Reach: &reach.Client{Getter: f}, Path: func() (string, bool) { return path, true },
		Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}, f, &path
}

func always() bool { return true }

func waitAsked(t *testing.T, u *Updater) {
	t.Helper()
	for i := 0; i < 400; i++ {
		u.mu.Lock()
		asked := u.running != nil && u.running.asked
		u.mu.Unlock()
		if asked {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the second caller did not join")
}

func TestAManualUpdateDuringTheDailyCheckSharesOneDownload(t *testing.T) {
	u, f, path := slow(t, 200)
	daily, manual := make(chan refreshed), make(chan refreshed)
	go func() {
		month, ok, told := u.Refresh(context.Background(), nil, always)
		daily <- refreshed{month, ok, told}
	}()
	<-f.started
	go func() {
		month, ok := u.Update(context.Background(), nil)
		manual <- refreshed{month: month, ok: ok}
	}()
	waitAsked(t, u)
	close(f.free)
	if d := <-daily; d != (refreshed{"2026-12", true, true}) {
		t.Errorf("daily %+v: the manual update tells the user", d)
	}
	if m := <-manual; m != (refreshed{month: "2026-12", ok: true}) {
		t.Errorf("manual %+v", m)
	}
	if n := f.asked.Load(); n != 1 || Check(*path) != nil {
		t.Errorf("%d downloads", n)
	}
	if left, _ := filepath.Glob(*path + ".*"); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

func TestTheDailyCheckDuringAManualUpdateIsQuiet(t *testing.T) {
	u, f, _ := slow(t, 200)
	manual, daily := make(chan bool), make(chan refreshed)
	go func() { _, ok := u.Update(context.Background(), nil); manual <- ok }()
	<-f.started
	go func() {
		month, ok, told := u.Refresh(context.Background(), nil, always)
		daily <- refreshed{month, ok, told}
	}()
	time.Sleep(30 * time.Millisecond)
	close(f.free)
	if !<-manual || <-daily != (refreshed{"2026-12", true, true}) || f.asked.Load() != 1 {
		t.Fatalf("%d downloads", f.asked.Load())
	}
}

func TestTheDailyCheckAloneTellsTheUser(t *testing.T) {
	u, f, _ := slow(t, 200)
	close(f.free)
	if month, ok, told := u.Refresh(context.Background(), nil, always); month != "2026-12" || !ok || told {
		t.Fatalf("%s %v %v", month, ok, told)
	}
	if month, ok, told := u.Refresh(context.Background(), nil, func() bool { return false }); month != "" || !ok || !told || f.asked.Load() != 1 {
		t.Fatalf("a fresh database is downloaded: %s %v %v", month, ok, told)
	}
	u, f, _ = slow(t, 503)
	close(f.free)
	if text, ok, told := u.Refresh(context.Background(), nil, always); text != "HTTP 503" || ok || told {
		t.Fatalf("%s %v %v", text, ok, told)
	}
}

func TestAManualUpdateAfterAFailedOrFreshCheckRunsItself(t *testing.T) {
	u, f, _ := slow(t, 503)
	go func() { <-f.started; waitAsked(t, u); close(f.free) }()
	daily := make(chan refreshed)
	go func() {
		month, ok, told := u.Refresh(context.Background(), nil, always)
		daily <- refreshed{month, ok, told}
	}()
	for f.asked.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if text, ok := u.Update(context.Background(), nil); ok || text != "HTTP 503" || f.asked.Load() != 4 {
		t.Fatalf("%s %v, %d downloads", text, ok, f.asked.Load())
	}
	if d := <-daily; d != (refreshed{"HTTP 503", false, false}) {
		t.Fatalf("%+v", d)
	}
	u, f, _ = slow(t, 200)
	close(f.free)
	checking, goOn := make(chan struct{}), make(chan struct{})
	go func() {
		u.Refresh(context.Background(), nil, func() bool { close(checking); <-goOn; return false })
	}()
	<-checking
	go func() { waitAsked(t, u); close(goOn) }()
	if month, ok := u.Update(context.Background(), nil); month != "2026-12" || !ok {
		t.Fatalf("%q %v", month, ok)
	}
}

func TestAnUpdateToAnotherPathRunsAgain(t *testing.T) {
	u, f, path := slow(t, 200)
	first := *path
	var now atomic.Pointer[string]
	now.Store(&first)
	u.Path = func() (string, bool) { return *now.Load(), true }
	go u.Refresh(context.Background(), nil, always)
	<-f.started
	second := filepath.Join(t.TempDir(), "other.mmdb")
	go func() { waitAsked(t, u); now.Store(&second); close(f.free) }()
	if _, ok := u.Update(context.Background(), nil); !ok || Check(second) != nil {
		t.Fatal("the database is not at the new path")
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatal(err)
	}
}

func TestAPathChangedAfterTheDownloadIsNotTakenAsDone(t *testing.T) {
	u, f, path := slow(t, 200)
	first, second := *path, filepath.Join(t.TempDir(), "other.mmdb")
	var asked atomic.Int32
	u.Path = func() (string, bool) {
		if asked.Add(1) == 1 {
			return first, true
		}
		return second, true
	}
	go u.Refresh(context.Background(), nil, always)
	<-f.started
	go func() { waitAsked(t, u); close(f.free) }()
	month, ok := u.Update(context.Background(), nil)
	if month != "2026-12" || !ok || Check(first) != nil || Check(second) != nil || f.asked.Load() != 2 {
		t.Fatalf("%q %v, %d downloads, new path: %v", month, ok, f.asked.Load(), Check(second))
	}
}

func TestAStoppedDailyCheckEndsAndLeavesNothing(t *testing.T) {
	u, f, path := slow(t, 200)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan refreshed)
	go func() {
		month, ok, told := u.Refresh(ctx, nil, always)
		done <- refreshed{month, ok, told}
	}()
	<-f.started
	waiting := make(chan refreshed)
	other, giveUp := context.WithCancel(context.Background())
	go func() {
		month, ok, told := u.Refresh(other, nil, always)
		waiting <- refreshed{month, ok, told}
	}()
	time.Sleep(20 * time.Millisecond)
	giveUp()
	if w := <-waiting; w != (refreshed{"", false, true}) {
		t.Fatalf("%+v", w)
	}
	stop()
	select {
	case d := <-done:
		if d.ok {
			t.Fatalf("%+v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("goes on")
	}
	if left, _ := filepath.Glob(*path + "*"); len(left) != 0 || f.asked.Load() != 1 {
		t.Fatalf("left %v, %d downloads", left, f.asked.Load())
	}
	close(f.free)
	if _, ok := u.Update(context.Background(), nil); !ok {
		t.Fatal("blocked after a stop")
	}
}
