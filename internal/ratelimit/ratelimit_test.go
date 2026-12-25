package ratelimit

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/auth"
)

func TestParseMatchesLimits(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "parse.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		In    string  `json:"in"`
		Items [][]any `json:"items"`
		Error string  `json:"error"`
	}
	json.Unmarshal(raw, &cases)
	for _, c := range cases {
		items, err := ParseMany(c.In)
		if c.Error != "" {
			if err == nil {
				t.Errorf("%q accepted", c.In)
			}
			continue
		}
		if err != nil || len(items) != len(c.Items) {
			t.Errorf("%q: %v %v", c.In, items, err)
			continue
		}
		for i, it := range items {
			w := c.Items[i]
			if (it.Amount != math.MaxInt64 && float64(it.Amount) != w[0].(float64)) || float64(it.Multiples) != w[1].(float64) || it.G.Name != w[2].(string) ||
				it.Key("1.2.3.4", "scope") != w[3].(string) || it.Expiry() != time.Duration(w[4].(float64))*time.Second {
				t.Errorf("%q item %d: %+v want %v", c.In, i, it, w)
			}
		}
	}
}

func TestCheckOrderAndDeductions(t *testing.T) {
	clock := time.Unix(1766100000, 0)
	l := &Limiter{Store: &auth.RateStore{ConfigDir: t.TempDir(), Now: func() time.Time { return clock }}}
	ip := func() string { return "10.0.0.1" }
	exempt := false
	limits := []*Limit{
		{Value: "2 per hour", Key: ip},
		{Value: "1 per minute", Scope: "login-failures", Shared: true, Key: func() string { return "account" }, DeductWhen: "failed", Exempt: func() bool { return exempt }},
	}
	b, pending, err := l.Check("ep", "POST", limits)
	if err != nil || b != nil || len(pending) != 1 {
		t.Fatalf("%v %v %v", b, pending, err)
	}
	if l.Store.Get("LIMITER/10.0.0.1/ep/2/1/hour") != 1 || l.Store.Get("LIMITER/account/login-failures/1/1/minute") != 1 {
		t.Fatal("hit or reservation went to the wrong key")
	}
	l.Settle(pending[0], false)
	if l.Store.Get("LIMITER/account/login-failures/1/1/minute") != 0 {
		t.Fatal("a reservation that was not a failure was kept")
	}
	_, pending, _ = l.Check("ep", "POST", []*Limit{limits[1]})
	l.Deduct(pending[0])
	b, _, _ = l.Check("ep", "POST", limits)
	if b == nil || b.Item.G.Name != "minute" {
		t.Fatalf("shorter window must be checked first and stop: %v", b)
	}
	if l.Store.Get("LIMITER/10.0.0.1/ep/2/1/hour") != 1 {
		t.Fatal("a later limit was hit after the first breach")
	}
	exempt = true
	if b, _, _ := l.Check("ep", "POST", limits); b != nil {
		t.Fatal("exempt limit checked")
	}
	if b, _, _ := l.Check("ep", "POST", limits); b == nil {
		t.Fatal("2 per hour not enforced")
	}
	methods := []*Limit{{Value: "1 per minute", Key: ip, Methods: []string{"post"}}}
	for i := 0; i < 3; i++ {
		if b, _, _ := l.Check("other", "GET", methods); b != nil {
			t.Fatal("method filter ignored")
		}
	}
	if b, _, _ := l.Check("x", "POST", []*Limit{{Value: "1 per minute", Key: func() string { return "" }}}); b != nil {
		t.Fatal("empty key must be skipped like flask-limiter")
	}
}

func TestFailureLimit(t *testing.T) {
	def := "30 per minute;200 per hour"
	for raw, want := range map[string]string{" 5 per minute ": "5 per minute", "off": "", "NONE": "", "": "", "bogus": def} {
		if got := FailureLimit(raw, true, def, nil); got != want {
			t.Errorf("%q: %q want %q", raw, got, want)
		}
	}
	if FailureLimit("", false, def, nil) != def {
		t.Fatal("unset")
	}
}

func TestReservationsHoldUnderAParallelBurst(t *testing.T) {
	clock := time.Unix(1766100000, 0)
	l := &Limiter{Store: &auth.RateStore{ConfigDir: t.TempDir(), Now: func() time.Time { return clock }}}
	limits := []*Limit{{Value: "5 per minute", Scope: "confirm-failures", Shared: true,
		Key: func() string { return "10.0.0.1" }, DeductWhen: "failed"}}
	var wg sync.WaitGroup
	var allowed atomic.Int32
	start := make(chan struct{})
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			b, pending, err := l.Check("ep", "POST", limits)
			if err != nil {
				t.Error(err)
				return
			}
			if b == nil {
				allowed.Add(1)
			}
			for _, p := range pending {
				l.Settle(p, b == nil)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := allowed.Load(); n != 5 {
		t.Fatalf("%d of 40 parallel attempts allowed, want 5", n)
	}
	if got := l.Store.Get("LIMITER/10.0.0.1/confirm-failures/5/1/minute"); got != 5 {
		t.Fatalf("count %d, want 5", got)
	}
}
