package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func unusual(blob []byte) bool {
	var doc yaml.Node
	return UnusualText(string(blob)) != "" || yaml.Unmarshal(blob, &doc) != nil || UnusualYAML(string(blob), &doc) != ""
}

func TestTMWrittenFilesAreUsual(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "*", "config", "manager.yml"))
	files = append(files, filepath.Join("..", "..", "contract", "fixture", "config", "manager.yml"))
	if len(files) < 18 {
		t.Fatalf("%d fixtures", len(files))
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Document(b); err != nil || unusual(b) {
			t.Errorf("%s: %v", p, err)
		}
	}
	g := loadGolden(t)
	writes := 0
	for _, c := range g.Cases {
		for _, w := range c.Writes {
			writes++
			if unusual([]byte(w.Out)) {
				t.Errorf("%s: written file is unusual:\n%s", c.Name, w.Out)
			}
		}
	}
	if writes < 100 {
		t.Fatalf("only %d written files", writes)
	}
	t.Logf("%d fixtures, %d written files", len(files), writes)
}

func TestUnusualYAML(t *testing.T) {
	for _, c := range []struct {
		yaml string
		odd  bool
	}{
		{"a: 1\n", false}, {"a: '!x'\n", false}, {"a: b!c\n", false}, {"a: \"x\\ty\"\n", false},
		{"a: 2001-12-14\n", false}, {"a: 2001-12-14 21:59:43.10 -5\n", true}, {"a: 2001-12-14T21:59:43Z\n", false},
		{"a: 2004-02-29\n", false}, {"a: &x 1\nb: *x\n", false}, {"b: &b {c: 1}\n<<: *b\n", false},
		{"a: 2001-1-1\n", false}, {"\ufeffa: !x 1\n", true}, {"a: 1\r\nb: !x 2\r\n", true},
		{"a: !!str 1\n", true}, {"a: ! 1\n", true}, {"a: &x !y 1\n", true}, {"a: !y &x 1\n", true},
		{"a: !\n  b: 1\n", true}, {"? !x a\n: 1\n", true}, {"--- !!set\n? a\n", true}, {"a: [!x 1]\n", true},
		{"%YAML 1.1\n---\na: 1\n", true}, {"%TAG !e! tag:x,2000:\n---\na: !e!b 1\n", true},
		{"a: 1\u0085b: 2\n", true}, {"a: \"x\u0085y\"\n", true}, {"a: 1 # x\u0085\n", true}, {"a: 1\u2028", true}, {"a: 1\u2029", true}, {"a:\t1\n", true}, {"a: 1 #\tc\n", true},
		{"b: &b {c: 1}\n<<: *b\n<<: *b\n", true}, {"a: 2001-13-01\n", true}, {"a: 2001-02-30\n", true},
		{"a: 0000-01-01\n", true}, {"a: 2001-01-01T25:00:00\n", true}, {"a: 2001-01-01T23:60:00\n", true},
		{"a: 2001-01-01T23:00:60\n", true}, {"a: 2001-01-01T23:00:00+99:99\n", true}, {"a: 2001-01-01T23:00:00-24\n", true},
		{"a: 2001-01-01T23:00:00.1234567\n", true}, {"a: 2001-01-01 23:00:00 +1:60\n", true}, {"2001-13-01: a\n", true},
		{"a: [2001-02-29]\n", true}, {"a: &x ! 1\n", true}, {"a: &x !\n  b: 1\n", true}, {"\ufeffa: ! 1\n", true},
		{"a: 1\rb: ! 2\r", true}, {"a: 1\r\nb: ! 2\r\n", true}, {"\ufeffa: 1\nb: [x, y]\n", false},
		{"a: 1\rb: [x, y]\rc: {d: e}\r", false}, {"\ufeffa: \"\u00e9\"\nb: [x, y]\n", false},
	} {
		if got := unusual([]byte(c.yaml)); got != c.odd {
			t.Errorf("%q: unusual %v, want %v", c.yaml, got, c.odd)
		}
	}
}

func TestStrictStamp(t *testing.T) {
	for _, c := range []struct {
		v  string
		ok bool
	}{
		{"2001-12-14", true}, {"2004-02-29", true}, {"0001-01-01", true}, {"9999-12-31T23:59:59.999999+23:59", true},
		{"2001-12-14 21:59:43.10 -5", true}, {"2001-12-14t21:59:43Z", true},
		{"0000-01-01", false}, {"2001-00-01", false}, {"2001-13-01", false}, {"2001-12-00", false}, {"2001-02-29", false},
		{"2001-04-31", false}, {"2001-01-01T24:00:00", false}, {"2001-01-01T23:60:00", false}, {"2001-01-01T23:00:60", false},
		{"2001-01-01T23:00:00.1234567", false}, {"2001-01-01T23:00:00+24", false}, {"2001-01-01T23:00:00-23:60", false},
		{"2001-01-01T23:00:00+1:99", false}, {"x", false},
	} {
		if got := strictStamp(c.v); got != c.ok {
			t.Errorf("%q: %v want %v", c.v, got, c.ok)
		}
	}
}

func TestTimestampLikeTextStaysText(t *testing.T) {
	for _, v := range []string{"2001-1-01", "2001-1-1", "2001-12-1", "2001-12-14"} {
		data, err := Document([]byte("a: " + v + "\n"))
		if got, _ := data.Get("a"); err != nil || PyStr(got) != v {
			t.Errorf("%s: %#v %v", v, got, err)
		}
	}
}

func TestTheReasonNamesTheLineAndNoValue(t *testing.T) {
	for _, c := range []struct{ yaml, want string }{
		{"a: 1 # x\tc\n", ""},
		{"%YAML 1.1\n---\na: yes\n", ""},
		{"a: 1\u2028", ""},
		{"a: 1\nb: !x hunter2\n", "line 2: a value that is not a valid !x"},
		{"b: &b {c: 1}\n<<: *b\n<<: *b\n", "line 1: more than one merge key (<<) in a map"},
		{"a: 1\nb: 2\na: hunter2\n", "line 3: the key \"a\" is given twice"},
		{"a: 1\nb: [hunter2\n", "line 3: "},
		{"- x\n", "it is not a map of settings"},
		{"\xff: 1\n", "the file is not UTF-8 text"},
		{laughs(9), "aliases expand to too many values"},
		{"a: " + strings.Repeat("[", 450) + strings.Repeat("]", 450) + "\n", "line 1: nested too deep"},
	} {
		_, err := Document([]byte(c.yaml))
		got := ""
		if err != nil {
			got = err.Error()
		}
		if !strings.HasPrefix(got, c.want) || (got == "") != (c.want == "") || strings.Contains(got, "hunter2") {
			t.Errorf("%.60q: %q, want %q", c.yaml, got, c.want)
		}
	}
}

func TestValuesOutOfRangeAreNamed(t *testing.T) {
	for yaml, want := range map[string]string{
		"a: 1\n":                       "",
		"route_check_interval: .inf\n": "route_check_interval: ",
		"session_epoch: 1e400\n":       "session_epoch: ",
		"cert_resolver: 0x" + strings.Repeat("f", 4400) + "\n": "Exceeds the limit",
	} {
		data, err := Document([]byte(yaml))
		if err != nil {
			t.Fatal(err)
		}
		if got := Problem(data); (got == nil) != (want == "") || got != nil && !strings.HasPrefix(got.Error(), want) {
			t.Errorf("%.40q: %v, want %q", yaml, got, want)
		}
	}
}

func TestUnusualNodeOutsideTheSource(t *testing.T) {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "a", Line: 3, Column: 1}
	if got := unusualNode(n, splitSource("a: 1\n"), map[*yaml.Node]bool{}); got != featurePlace {
		t.Fatalf("%q", got)
	}
	n.Line = 1
	if got := unusualNode(n, splitSource("a: 1\n"), map[*yaml.Node]bool{}); got != "" {
		t.Fatalf("%q", got)
	}
}
