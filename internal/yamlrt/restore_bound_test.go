package yamlrt

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestFlatRestoreHonoursLimit(t *testing.T) {
	big := "{{ " + strings.Repeat("v", 100<<10) + " }}"
	r := NewRestorer(map[string]string{"__TM_TEMPLATE_0__": big})
	s := strings.Repeat("__TM_TEMPLATE_0__ ", 1000)
	if out, ok := r.RestoreLimited(s, 1<<20); ok || out != "" {
		t.Fatalf("flat restore grew to %d bytes past the limit", len(out))
	}
	exact := len(big) + 1
	if out, ok := r.RestoreLimited("__TM_TEMPLATE_0__ ", exact); !ok || len(out) != exact {
		t.Fatalf("restore at the limit refused: %v %d", ok, len(out))
	}
	if _, ok := r.RestoreLimited("__TM_TEMPLATE_0__ ", exact-1); ok {
		t.Fatal("restore one byte over the limit allowed")
	}
}

func TestRestoreStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := NewRestorer(map[string]string{"__TM_TEMPLATE_0__": "{{ x }}"})
	if _, ok := r.RestoreContext(ctx, strings.Repeat("__TM_TEMPLATE_0__ ", 5000), 1<<20); ok {
		t.Fatal("cancelled restore went on")
	}
}

func TestTemplateChainsAreNotExpanded(t *testing.T) {
	src := "x: '__TM_TEMPLATE_0__'\n"
	for i := range 22 {
		src += fmt.Sprintf("t%d: '{{ __TM_TEMPLATE_%d__ __TM_TEMPLATE_%d__ }}'\n", i, i+1, i+1)
	}
	src += "end: '{{ x }}'\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := d.Bytes(); err != nil || string(out) != src {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestRestoreNeverReturnsMoreThanTheLimit(t *testing.T) {
	long := strings.Repeat("a", 100) + "__TM_TEMPLATE_9__"
	flat := NewRestorer(map[string]string{"__TM_TEMPLATE_0__": "{{ x }}"})
	if _, ok := flat.RestoreLimited(long, 10); ok {
		t.Fatal("flat restore returned text over the limit")
	}
}

func TestBytesRefusesFlatFanOut(t *testing.T) {
	d, err := Parse([]byte("t: '{{ " + strings.Repeat("v", 1<<20) + " }}'\nx: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	d.Root.Content[3].Value = strings.Repeat("__TM_TEMPLATE_0__ ", 40)
	if out, err := d.Bytes(); err != ErrRestoreTooLarge || out != nil {
		t.Fatalf("fan-out dumped to %d bytes, err %v", len(out), err)
	}
}
