package yamlperf

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const peakLimit = 2 * routes.RequestBudget

var peakMu sync.Mutex

func heapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

func peakDuring(f func()) uint64 {
	peakMu.Lock()
	defer peakMu.Unlock()
	old := debug.SetGCPercent(5)
	defer debug.SetGCPercent(old)
	runtime.GC()
	base := heapObjects()
	var peak atomic.Uint64
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			if h := heapObjects(); h > peak.Load() {
				peak.Store(h)
			}
			select {
			case <-done:
				return
			case <-time.After(200 * time.Microsecond):
			}
		}
	}()
	f()
	close(done)
	<-stopped
	if h := heapObjects(); h > peak.Load() {
		peak.Store(h)
	}
	if peak.Load() < base {
		return 0
	}
	return peak.Load() - base
}

func flowList(size int) string {
	return "x: [" + strings.TrimSuffix(strings.Repeat("0,", size/2), ",") + "]\n"
}

func denseMap(size int) string {
	var b strings.Builder
	b.WriteString("x: {")
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "%x: 0,", i)
	}
	b.WriteString("y: 0}\n")
	return b.String()
}

func writeFiles(t *testing.T, n int, src func(i int) string) []string {
	dir := t.TempDir()
	paths := make([]string, n)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("f%03d.yml", i))
		if err := os.WriteFile(paths[i], []byte(src(i)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func readAll(paths []string) bool {
	b := routes.NewBudget()
	var kept []*routes.Parsed
	whole := true
	for _, p := range paths {
		f, err := routes.ReadFileContext(context.Background(), b, p)
		if err != nil {
			return false
		}
		if f.Error != nil && *f.Error == routes.TooLarge {
			if f.Display.Len() > 0 {
				panic("a file that is too large shows a part")
			}
			whole = false
		}
		kept = append(kept, f)
	}
	runtime.KeepAlive(kept)
	return whole
}

func reportPeak(t *testing.T, name string, peak uint64) {
	t.Logf("%s: peak %d MiB", name, peak>>20)
	if peak > peakLimit {
		t.Errorf("%s: peak %d MiB above %d MiB", name, peak>>20, peakLimit>>20)
	}
}

func TestLiveMemoryOneLargeFile(t *testing.T) {
	cases := map[string]string{
		"flow-list-15MiB": flowList(15 << 20),
		"dense-map-15MiB": denseMap(15 << 20),
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			paths := writeFiles(t, 1, func(int) string { return src })
			ok := true
			peak := peakDuring(func() { ok = readAll(paths) })
			if ok {
				t.Fatal("read in one request")
			}
			reportPeak(t, name, peak)
		})
	}
}

func TestLiveMemoryManyListFiles(t *testing.T) {
	for _, size := range []int{64 << 10, 1 << 20} {
		name := fmt.Sprintf("list-200x%dKiB", size>>10)
		t.Run(name, func(t *testing.T) {
			paths := writeFiles(t, 200, func(int) string { return flowList(size) })
			ok := true
			peak := peakDuring(func() { ok = readAll(paths) })
			if ok {
				t.Fatal("200 files read in one request")
			}
			reportPeak(t, name, peak)
		})
	}
}

func TestLiveMemoryToggleOneLargeFile(t *testing.T) {
	paths := writeFiles(t, 1, func(int) string { return flowList(15 << 20) })
	raw := &routes.RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "b"), T: i18n.Null}
	env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	var err error
	var res *routes.EditResult
	peak := peakDuring(func() { res, err = routes.Toggle(env, "r0", false) })
	if err != nil || res.Status != 409 || res.Writes() || !strings.Contains(fmt.Sprint(res.Body["message"]), "too large") {
		t.Fatalf("toggle over a 15 MiB file: %v %+v", err, res)
	}
	reportPeak(t, "toggle-1x15MiB", peak)
}

func TestLiveMemoryToggleManyFiles(t *testing.T) {
	for _, size := range []int{64 << 10, 1 << 20} {
		name := fmt.Sprintf("toggle-200x%dKiB", size>>10)
		t.Run(name, func(t *testing.T) {
			paths := writeFiles(t, 200, func(i int) string {
				if i == 0 {
					return "http:\n  routers:\n    r0: {rule: Host(`a`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://a'}]}}\n"
				}
				return flowList(size)
			})
			raw := &routes.RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "b"), T: i18n.Null}
			env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
			var err error
			var res *routes.EditResult
			peak := peakDuring(func() { res, err = routes.Toggle(env, "r0", false) })
			if err != nil || res.Status != 409 || res.Writes() || !strings.Contains(fmt.Sprint(res.Body["message"]), "too large") {
				t.Fatalf("toggle over 200 large files: %v %+v", err, res)
			}
			reportPeak(t, name, peak)
		})
	}
}

func TestLiveMemorySaveOneLargeFile(t *testing.T) {
	paths := writeFiles(t, 1, func(int) string { return flowList(15 << 20) })
	raw := &routes.RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "b"), T: i18n.Null}
	env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
	var err error
	var res *routes.EditResult
	peak := peakDuring(func() {
		res, err = routes.Save(env, routes.SaveInput{Form: saveForm("r0", true), Settings: saveSettings})
	})
	if err != nil || res.Status != 409 || res.Writes() || !strings.Contains(fmt.Sprint(res.Body["message"]), "too large") {
		t.Fatalf("save over a 15 MiB file: %v %+v", err, res)
	}
	reportPeak(t, "save-1x15MiB", peak)
}

func TestLiveMemorySaveManyFiles(t *testing.T) {
	for _, size := range []int{64 << 10, 1 << 20} {
		name := fmt.Sprintf("save-200x%dKiB", size>>10)
		t.Run(name, func(t *testing.T) {
			paths := writeFiles(t, 200, func(i int) string {
				if i == 0 {
					return "http:\n  routers:\n    r0: {rule: Host(`a`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://a'}]}}\n"
				}
				return flowList(size)
			})
			raw := &routes.RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "b"), T: i18n.Null}
			env := &routes.EditEnv{Raw: raw, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
			var err error
			var res *routes.EditResult
			peak := peakDuring(func() {
				res, err = routes.Save(env, routes.SaveInput{Form: saveForm("r0", true), Settings: saveSettings})
			})
			if err != nil || res.Status != 409 || res.Writes() || !strings.Contains(fmt.Sprint(res.Body["message"]), "too large") {
				t.Fatalf("save over 200 large files: %v %+v", err, res)
			}
			reportPeak(t, name, peak)
		})
	}
}
