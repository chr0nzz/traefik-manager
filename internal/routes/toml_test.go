package routes

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestEntryPointsOfATOMLFile(t *testing.T) {
	const want = "[{web [] false } {secure [auth@file gzip] true modern}]"
	for name, text := range map[string]string{
		"tables":   "[entryPoints]\n  [entryPoints.web]\n    address = \":80\"\n  [entryPoints.secure]\n    address = ':443' # tls\n  [entryPoints.secure.http]\n    middlewares = [\"auth@file\", 'gzip']\n    [entryPoints.secure.http.tls]\n      options = \"modern\"\n",
		"dotted":   "log.level = \"INFO\"\nentryPoints.web.address = \":80\"\nentryPoints.secure.http.middlewares = [\n  \"auth@file\", # one\n  \"gzip\",\n]\nentryPoints.secure.http.tls.options = \"\"\"modern\"\"\"\n",
		"inline":   "entryPoints = { web = { address = \":80\" }, secure = { http = { middlewares = [\"auth@file\", \"gzip\"], tls = { options = 'modern' } } } }\n",
		"quoted":   "[\"entryPoints\".'web']\n[entrypoints . secure . \"http\"]\nmiddlewares = [\"\\u0061uth@file\", \"gzip\"]\ntls = {options = \"mod\\x65rn\"}\n",
		"the rest": "a = 1979-05-27T07:32:00Z\nb = +1_000\nc = [[1, 2], [\"a\"]]\nd = '''\n[entryPoints.no]\n'''\ne = \"\"\"a \\\n   b \\\"\" \"\"\"\nf = inf\n[[x.y]]\nz = 1\n[[x.y]]\nz = 2\n[x.y.deep]\nk = true\n[entryPoints.web]\n[entryPoints.secure.http]\nmiddlewares = [\"auth@file\", \"gzip\"]\n[entryPoints.secure.http.tls]\noptions = \"modern\"\r\n",
	} {
		points, known := EntryPointsOf(text)
		if got := fmt.Sprint(points); !known || got != want {
			t.Errorf("%s: %v %s", name, known, got)
		}
	}
}

func TestATextThatIsNoStaticConfigIsNotKnown(t *testing.T) {
	for _, text := range []string{"[entryPoints\n", "a = \"b\nc = 1\n", "a = [1, 2\n", "a = {b = 1\n", "a = 1\na = 2\n", "a = 1\n[a.b]\n", "a = 1 b = 2\n", "a = \"\\q\"\n", "a = \"\\ud800\"\n", "a = '''x\n",
		"= 1\n", "a = \n", "a = word\n", "a = " + strings.Repeat("[", 100000), "a: [\n", "- a\n", "a: 1\n---\nb: 2\n", "a = \"\xff\"\n", strings.Repeat("a.", 100) + "a = 1\n", strings.Repeat("#", maxStaticText+1),
		"a = [" + strings.Repeat("0,", maxTomlValues) + "]\n", strings.Repeat("[[a]]\n", maxTomlValues+1)} {
		if points, known := EntryPointsOf(text); known || points != nil {
			t.Errorf("%.40q: %v %v", text, points, known)
		}
	}
	for _, text := range []string{"", "\n \n", "# nothing\n", "api: {}\n", "a: &a [*a]\n", "\ufeffapi = {}\n"} {
		if points, known := EntryPointsOf(text); !known || len(points) != 0 {
			t.Errorf("%q: %v %v", text, points, known)
		}
	}
}

func TestALargeTOMLFileIsReadAtOnce(t *testing.T) {
	var b strings.Builder
	for i := range 40000 {
		fmt.Fprintf(&b, "[entryPoints.e%d.http]\nmiddlewares = [\"m%d\"]\n", i, i)
	}
	start := time.Now()
	points, known := EntryPointsOf(b.String())
	if took := time.Since(start); !known || len(points) != 40000 || took > 10*time.Second {
		t.Errorf("%v, %d entry points in %v", known, len(points), took)
	}
}

func FuzzTOML(f *testing.F) {
	f.Add("[a.b]\nc = \"\\u0041\" # x\nd = [1, {e = '''f'''}]\n[[g]]\n")
	f.Fuzz(func(t *testing.T, text string) { tomlRoot(text) })
}
