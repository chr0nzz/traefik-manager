package routes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func manyTemplates(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("\"{{ .A%d }}\"", i)
	}
	return "http:\n  routers:\n    r:\n      rule: [" + strings.Join(parts, ", ") + "]\n"
}

func TestManyTemplatesParseInLinearTime(t *testing.T) {
	small, big := manyTemplates(2500), manyTemplates(20000)
	timed := func(src string) time.Duration {
		start := time.Now()
		p, err := ParseText("t.yml", src)
		if err != nil {
			t.Fatal(err)
		}
		r, _ := p.Display.Get("http")
		if r == nil {
			t.Fatal("no http")
		}
		return time.Since(start)
	}
	timed(small)
	a, b := timed(small), timed(big)
	if b > 40*a+200*time.Millisecond {
		t.Fatalf("8x input: %v then %v", a, b)
	}
}

func TestTemplatesRestoredInValues(t *testing.T) {
	p, err := ParseText("t.yml", "http:\n  routers:\n    r:\n      rule: \"Host(`{{ .A }}`) && {{.B}}\"\n      x: '__TM_TEMPLATE_0__TM_TEMPLATE_1__'\n")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := p.Display.Get("http")
	rs, _ := h.(*Dict).Get("routers")
	r, _ := rs.(*Dict).Get("r")
	rule, _ := r.(*Dict).Get("rule")
	x, _ := r.(*Dict).Get("x")
	if rule != "Host(`{{ .A }}`) && {{.B}}" || x != "__TM_TEMPLATE_0__TM_TEMPLATE_1__" {
		t.Fatalf("%q %q", rule, x)
	}
}

func TestTemplateChainsStayText(t *testing.T) {
	var b strings.Builder
	b.WriteString("http:\n  x: [")
	for i := range 40 {
		fmt.Fprintf(&b, "\"{{ __TM_TEMPLATE_%d__ __TM_TEMPLATE_%d__ }}\", ", i+1, i+1)
	}
	b.WriteString("a]\n")
	p, err := ParseText("t.yml", b.String())
	if err != nil {
		t.Fatal(err)
	}
	h, _ := p.Display.Get("http")
	x, _ := h.(*Dict).Get("x")
	if got := x.([]any)[3]; got != "{{ __TM_TEMPLATE_4__ __TM_TEMPLATE_4__ }}" {
		t.Fatalf("%v", got)
	}
}

type countingCtx struct {
	context.Context
	calls atomic.Int64
	after int64
}

func (c *countingCtx) Err() error {
	if c.calls.Add(1) >= c.after {
		return context.Canceled
	}
	return nil
}

func TestParseStopsWhenCancelled(t *testing.T) {
	src := manyTemplates(20000)
	ctx := &countingCtx{Context: context.Background(), after: 6}
	if _, err := ParseTextContext(ctx, nil, "t.yml", src); !errors.Is(err, ErrUndecided) {
		t.Fatalf("err %v", err)
	}
	if n := ctx.calls.Load(); n > 8 {
		t.Fatalf("checked %d times", n)
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadFileContext(done, nil, write(t, "a.yml", []byte("http: {}\n"))); !errors.Is(err, ErrUndecided) {
		t.Fatalf("read after cancel: %v", err)
	}
	if p, err := ReadFileContext(context.Background(), nil, write(t, "a.yml", []byte("http: {}\n"))); err != nil || p.Display.Len() != 1 {
		t.Fatalf("read: %v", err)
	}
}
