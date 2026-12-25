package dynconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const corpus = "../yamlrt/testdata/corpus"

func diff(want, got string) string {
	wl, gl := strings.Split(want, "\n"), strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			return fmt.Sprintf("line %d: want %q | got %q", i+1, w, g)
		}
	}
	return "trailing difference"
}

func TestLoadAndSaveMatchPython(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 195 {
		t.Fatalf("only %d cases", len(cases))
	}
	for name, want := range cases {
		i := strings.LastIndex(name, ".")
		stem, mode := name[:i], name[i+1:]
		dir := t.TempDir()
		p := filepath.Join(dir, stem+".yml")
		if stem != "missing" {
			src, err := os.ReadFile(filepath.Join(corpus, stem+".yml"))
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(p, src, 0o644)
		}
		d, err := Load(p)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if mode == "strip" {
			StripEmpty(d)
		}
		if err := Save(p, d, nil); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(p)
		if string(got) != want {
			t.Errorf("%s: %s", name, diff(want, string(got)))
		}
	}
}

func TestSaveUsesTheTemplatesOnDisk(t *testing.T) {
	p := filepath.Join(t.TempDir(), "dynamic.yml")
	os.WriteFile(p, []byte("http:\n  routers:\n    a:\n      rule: Host(`{{ env \"A\" }}`)\n"), 0o644)
	d, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Path("http", "routers", "a")
	if v := yamlrt.Lookup(r, "rule").Value; !strings.Contains(v, "__TM_TEMPLATE_0__") {
		t.Fatalf("template not replaced while loaded: %q", v)
	}
	if err := Save(p, d, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if !strings.Contains(string(got), "Host(`{{ env \"A\" }}`)") {
		t.Fatalf("template not restored: %s", got)
	}
}

func TestLoadRefusesWhatPythonRefuses(t *testing.T) {
	for _, stem := range []string{"err-tab", "err-dupkey"} {
		if _, err := Load(filepath.Join(corpus, stem+".yml")); err == nil {
			t.Errorf("%s loaded", stem)
		}
	}
}

func TestSaveKeepsLiteralMarkerText(t *testing.T) {
	var b strings.Builder
	b.WriteString("http:\n  routers:\n    a:\n      rule: '__TM_TEMPLATE_0__'\n")
	for i := range 22 {
		fmt.Fprintf(&b, "t%d: '{{ __TM_TEMPLATE_%d__ __TM_TEMPLATE_%d__ }}'\n", i, i+1, i+1)
	}
	b.WriteString("end: '{{ x }}'\n")
	path := filepath.Join(t.TempDir(), "dynamic.yml")
	os.WriteFile(path, []byte(b.String()), 0o644)
	d, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, d, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != b.String() {
		t.Fatalf("literal marker text changed:\n%s", got)
	}
}
