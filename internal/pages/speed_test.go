package pages

import (
	"encoding/json"
	"runtime"
	"sync"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
)

func sampleIndex(p *Pages, cats *i18n.Catalogs, tag string) Index {
	page := Index{Common: p.common(cats, place{tag: tag, path: "/"}), Apps: []any{}, UIPrefs: map[string]any{}, LogLineSteps: []int64{100}}
	page.CSRFToken = "token-" + tag
	return page
}

func TestManyLanguagesAtTheSameTime(t *testing.T) {
	cats := i18n.Load(localetest.Dir(t))
	p := &Pages{AssetVersion: "1"}
	want := map[string]string{}
	for _, tag := range cats.Tags() {
		body, err := (&Renderer{}).Render(cats, sampleIndex(p, cats, tag))
		if err != nil {
			t.Fatal(err)
		}
		want[tag] = string(body)
	}
	fresh := &Pages{AssetVersion: "1"}
	var wg sync.WaitGroup
	for range 4 {
		for _, tag := range cats.Tags() {
			wg.Go(func() {
				body, err := fresh.Render(cats, sampleIndex(fresh, cats, tag))
				if err != nil || string(body) != want[tag] {
					t.Errorf("%s: another page beside other requests (%v)", tag, err)
				}
				if _, err := fresh.Render(cats, NewSignIn(fresh.common(cats, place{tag: tag, path: "/login"}), "x")); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func BenchmarkLanguages(b *testing.B) {
	dir := localetest.Dir(b)
	for b.Loop() {
		cats := i18n.Load(dir)
		for _, tag := range cats.Tags() {
			cats.For(tag)
		}
		before := heap()
		b.StartTimer()
		p := &Pages{}
		for _, tag := range cats.Tags() {
			if l := p.language(cats, tag); l.err != nil {
				b.Fatal(l.err)
			}
		}
		b.StopTimer()
		b.ReportMetric(float64(heap()-before)/1e6, "MB/all")
		runtime.KeepAlive(p)
		b.StartTimer()
	}
}

func BenchmarkIndex(b *testing.B) {
	cats := i18n.Load(localetest.Dir(b))
	p := &Pages{}
	page := sampleIndex(p, cats, "de")
	if !json.Valid(page.I18NCatalog) {
		b.Fatal("no catalogue")
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := p.Render(cats, page); err != nil {
			b.Fatal(err)
		}
	}
}
