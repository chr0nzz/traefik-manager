package yamlrt

import "testing"

func TestLiteralMarkerTextIsNotATemplate(t *testing.T) {
	for _, raw := range []string{
		"a: '{{ one }}'\nb: __TM_TEMPLATE_0__\n",
		"a: __TM_TEMPLATE_0__ __TM_TEMPLATE_1__ {{ one }}\nb: '{{ two }}'\n",
		"a: '{{ __TM_TEMPLATE_1__ }}'\nb: '{{ two }}'\n",
		"a: '{{ one }}TM_TEMPLATE_0__'\nb: '__TM_TEMPLATE{{ two }}'\n",
		"a: '__TM_TEMPLATE___TM_TEMPLATE_0__'\nb: '{{ two }}'\n",
		"a: __TM_TEMPLATE_0__\n",
	} {
		clean, mapping := SanitizeTemplates(raw)
		if got, ok := NewRestorer(mapping).RestoreLimited(clean, MaxRestoreBytes); !ok || got != raw {
			t.Errorf("%q came back as %q", raw, got)
		}
	}
}

func TestNoTemplateNoMarkers(t *testing.T) {
	const raw = "a: __TM_TEMPLATE_0__\n"
	if clean, mapping := SanitizeTemplates(raw); clean != raw || len(mapping) != 0 {
		t.Fatalf("%q %v", clean, mapping)
	}
}
