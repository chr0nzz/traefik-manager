package yamlrt

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

func TestHiddenTemplatesComeBackUnchanged(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	pieces := []string{"a", "_", "__", "___", "TM_TEMPLATE_", "__TM_TEMPLATE_", "0", "1", "2", "01", "9", "12", "__TM_TEMPLATE_0__", "__TM_TEMPLATE_1__", "__TM_TEMPLATE_7__",
		"{", "}", " ", "{{ .A }}", "{{ __TM_TEMPLATE_1__ }}", "{{__TM_TEMPLATE_}}", "__TM_TEMPLATE"}
	for range 50000 {
		var b strings.Builder
		for range r.Intn(12) {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		raw := b.String()
		clean, mapping := SanitizeTemplates(raw)
		if got := restoreAll(t, NewRestorer(mapping), clean); got != raw {
			t.Fatalf("%q hidden as %q came back as %q", raw, clean, got)
		}
		if len(mapping) > 0 && strings.Contains(clean, "{{ .A }}") {
			t.Fatalf("%q: a template stayed in %q", raw, clean)
		}
	}
}

func TestManyTemplatesDump(t *testing.T) {
	parts := make([]string, 30000)
	for i := range parts {
		parts[i] = fmt.Sprintf("\"{{ .A%d }}\"", i)
	}
	src := "x: [" + strings.Join(parts, ", ") + "]\n"
	within(t, "templates", src, func() {
		d, err := Parse([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if got := mustBytes(t, d); !strings.Contains(got, "{{ .A29999 }}") {
			t.Fatalf("template lost")
		}
	})
}

func mustBytes(t *testing.T, d *Doc) string {
	t.Helper()
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func restoreAll(t *testing.T, r *Restorer, s string) string {
	t.Helper()
	out, ok := r.RestoreLimited(s, MaxRestoreBytes)
	if !ok {
		t.Fatal("restore refused")
	}
	return out
}
