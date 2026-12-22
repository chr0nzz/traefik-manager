package main

import (
	"encoding/hex"
	"strings"
	"testing"
)

func forgedPlaceholder(text string) string {
	return "__TM_TPL_" + hex.EncodeToString([]byte(text)) + "__"
}

func TestForgedPlaceholderIsWrittenAsText(t *testing.T) {
	value := forgedPlaceholder("x\n  evil:\n    rule: y")
	cfg := map[string]any{"http": map[string]any{"routers": map[string]any{"r": map[string]any{"rule": value}}}}
	out, err := marshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "evil:") {
		t.Fatalf("placeholder text was decoded into the file:\n%s", out)
	}
	var back map[string]any
	if err := unmarshalConfig(out, &back); err != nil {
		t.Fatal(err)
	}
	routers := back["http"].(map[string]any)["routers"].(map[string]any)
	if len(routers) != 1 || routers["r"].(map[string]any)["rule"] != string(hideTemplates([]byte(value))) {
		t.Fatalf("routers changed: %v", routers)
	}
}

func TestOnlyTemplateOrEscapePlaceholdersDecode(t *testing.T) {
	for _, text := range []string{"x\nb: c", "x", "{{ a }} b", "{{ a } }}", "{{ a }}\n{{ b }}", "__TM_TPL_41__", "\n"} {
		forged := "a: " + forgedPlaceholder(text)
		if got := string(showTemplates([]byte(forged))); got != forged {
			t.Errorf("%q decoded to %q", text, got)
		}
	}
	for _, text := range []string{"{{ a }}", "{{\n a }}", "__TM_TPL_", "{{}}"} {
		if got := string(showTemplates([]byte("a: " + templateToken + hex.EncodeToString([]byte(text)) + "__"))); got != "a: "+text {
			t.Errorf("%q decoded to %q", text, got)
		}
		forged := "a: " + forgedPlaceholder(text)
		if got := string(showTemplates([]byte(forged))); got != forged {
			t.Errorf("%q without the nonce decoded to %q", text, got)
		}
	}
}

func TestPlaceholderLikeTextRoundTrips(t *testing.T) {
	for _, in := range []string{
		"a: " + forgedPlaceholder("x\nb: c") + "\n",
		"a: " + forgedPlaceholder("{{ x }}") + "\n",
		"a: " + forgedPlaceholder("__TM_TPL_") + "\n",
		"a: __TM_TPL_41{{ .x }}\n",
		"a: __TM_TPL_{{ .x }}__\n",
		"a: {{ .x }}TM_TPL_41__\n",
		"a: __TM_TPL___TM_TPL_41__ __TM_TPL_zz__\n",
	} {
		var cfg map[string]any
		if err := unmarshalConfig([]byte(in), &cfg); err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if len(cfg) != 1 {
			t.Errorf("%q parsed to %v", in, cfg)
		}
		out, err := marshalConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != in {
			t.Errorf("round trip of %q gave %q", in, out)
		}
	}
}

func TestTemplatedValuesKeepTheirQuotes(t *testing.T) {
	in := "a: \"{{ .x }}\"\nb: '{{ .y }}'\nc: {{ .z }}\nd: \"pre {{ .w }} post\"\n\"{{ .k }}\": 1\n"
	var cfg map[string]any
	if err := unmarshalConfig([]byte(in), &cfg); err != nil {
		t.Fatal(err)
	}
	out, err := marshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := "\"{{ .k }}\": 1\na: \"{{ .x }}\"\nb: '{{ .y }}'\nc: {{ .z }}\nd: \"pre {{ .w }} post\"\n"
	if string(out) != want {
		t.Errorf("round trip gave:\n%s\nwant:\n%s", out, want)
	}
}

func TestNewTemplatedValueIsWrittenUnquoted(t *testing.T) {
	var cfg map[string]any
	if err := unmarshalConfig([]byte("a: x\n"), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["a"] = string(hideTemplates([]byte(`{{ env "NEW" }}`)))
	out, err := marshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "a: {{ env \"NEW\" }}\n" {
		t.Errorf("got %q", out)
	}
}

func TestPlaceholderMadeByAYAMLEscapeStaysText(t *testing.T) {
	want := "__TM_TPL_7b7b202e78207d7d__"
	for _, escaped := range []string{
		`\x5f_TM_TPL_7b7b202e78207d7d__`,
		`_\x5fTM_TPL_7b7b202e78207d7d__`,
		`\u005f_TM_TPL_7b7b202e78207d7d__`,
		`__TM\x5fTPL_7b7b202e78207d7d\x5f_`,
	} {
		var cfg map[string]any
		if err := unmarshalConfig([]byte(`a: "`+escaped+`"`+"\n"), &cfg); err != nil {
			t.Fatal(err)
		}
		out, err := marshalConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "{{") {
			t.Errorf("%s became a template:\n%s", escaped, out)
		}
		var back map[string]any
		if err := unmarshalConfig(out, &back); err != nil {
			t.Fatal(err)
		}
		if got := string(showTemplates([]byte(back["a"].(string)))); got != want {
			t.Errorf("%s read back as %q", escaped, got)
		}
	}
}
