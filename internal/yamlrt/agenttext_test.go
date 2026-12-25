package yamlrt

import (
	"encoding/hex"
	"math/rand"
	"strings"
	"testing"
)

func TestHiddenTextComesBack(t *testing.T) {
	h := NewTextHider()
	own := h.prefix + hex.EncodeToString([]byte("{{ x }}")) + "__"
	parts := []string{"{{ a }}", "{{", "}}", "{", "}", "__TM_TPL_", "_", "__TM_TEMPLATE_0__", own, own[:20], "x", " ", "\n", "caf\u00e9", "{{ \u00e9 }}"}
	r := rand.New(rand.NewSource(1))
	for range 20000 {
		var b strings.Builder
		for range r.Intn(8) {
			b.WriteString(parts[r.Intn(len(parts))])
		}
		text := b.String()
		if strings.Contains(text, "__TM_TPL_"+"_TM_TPL_") {
			continue
		}
		hidden := h.Hide(text)
		if got := h.Show(hidden); got != text {
			t.Fatalf("%q came back as %q", text, got)
		}
		if HasTemplate(hidden) {
			t.Fatalf("%q still holds a template: %q", text, hidden)
		}
	}
}

func TestOnlyOwnMarkersDecode(t *testing.T) {
	h, other := NewTextHider(), NewTextHider()
	if h.prefix == other.prefix {
		t.Fatal("two files share one marker")
	}
	token := func(p, body string) string { return p + hex.EncodeToString([]byte(body)) + "__" }
	for _, text := range []string{token(other.prefix, "{{ x }}"), token(h.prefix, "rm -rf"), token(h.prefix, "{{ a }} b {{ c }}"),
		token(h.prefix, "{{ \xff }}"), h.prefix + "7b7__", h.prefix + "__", h.prefix, h.prefix + "zz__"} {
		if got := h.Show(text); got != text {
			t.Errorf("%q decoded to %q", text, got)
		}
	}
	if got := h.Show(token(h.prefix, "{{ x }}")); got != "{{ x }}" {
		t.Errorf("own marker gave %q", got)
	}
}
