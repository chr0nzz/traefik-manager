package routes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func pqTestEnv(t *testing.T, texts ...string) (*EditEnv, []string) {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i, text := range texts {
		path := filepath.Join(dir, string(rune('a'+i))+".yml")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return &EditEnv{Raw: &RawEnv{Paths: paths, BackupDir: filepath.Join(dir, "backups"), Budget: NewBudget()}, Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, paths
}

func readAll(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		raw, _ := os.ReadFile(p)
		b.WriteString(filepath.Base(p) + "\n" + string(raw))
	}
	return b.String()
}

const (
	pqDefaultFile = "tls: {options: {default: {sniStrict: true}}}\nhttp: {routers: {c: {rule: r, service: s, tls: {}}}}\n"
	pqRouteFile   = "http: {routers: {tm: {rule: r, service: s, tls: {}}}}\n"
	pqRouteFile2  = "http: {routers: {tm2: {rule: r, service: s, tls: {}}}}\n"
)

func TestTheOpenRouteIsWrittenBeforeTheStrictProfile(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, pqRouteFile2)
	res, plan, err := PQOnly(env, PQOnlyInput{Names: []string{"X25519MLKEM768"}, Keep: []string{"c", "tm", "tm2"}})
	if err != nil || res.Status != 200 || len(res.writes) != 3 {
		t.Fatalf("%v %+v", err, res)
	}
	first, last := res.writes[0], res.writes[2]
	if last.path != paths[0] || !strings.Contains(string(last.data), "VersionTLS13") || !strings.Contains(string(first.data), "tm-compatible:") || !strings.Contains(string(first.data), "options: tm-compatible") {
		t.Errorf("order: %s\n%s\n%s", first.path, first.data, last.data)
	}
	for _, w := range res.writes[:2] {
		if strings.Contains(string(w.data), "VersionTLS13") {
			t.Errorf("%s is strict before the end", w.path)
		}
	}
	before := readAll(paths)
	for i := range res.writes {
		res, _, err := PQOnly(env, PQOnlyInput{Names: []string{"X25519MLKEM768"}, Keep: []string{"c", "tm", "tm2"}})
		if err != nil {
			t.Fatal(err)
		}
		held := res.writes[i].path
		os.Rename(held, held+".old")
		os.Mkdir(held, 0o755)
		if err := res.Apply(); err == nil {
			t.Errorf("write %d did not fail", i)
		}
		os.Remove(held)
		os.Rename(held+".old", held)
		if now := readAll(paths); now != before {
			t.Errorf("write %d failed and left\n%s", i, now)
		}
	}
	res, _, _ = PQOnly(env, PQOnlyInput{Names: []string{"X25519MLKEM768"}, Keep: []string{"c", "tm", "tm2"}})
	if err := res.Apply(); err != nil {
		t.Fatal(err)
	}
	env.Ledger = res.LedgerAfter
	back, plan, err := PQOnly(env, PQOnlyInput{Undo: true})
	if err != nil || back.Status != 200 || back.writes[0].path != paths[0] || strings.Contains(string(back.writes[0].data), "VersionTLS13") || len(plan.Left) != 0 {
		t.Fatalf("%v %+v", err, back)
	}
	if last := back.writes[len(back.writes)-1]; strings.Contains(string(last.data), "tm-compatible") {
		t.Errorf("%s", last.data)
	}
	if err := back.Apply(); err != nil || strings.Contains(readAll(paths), "tm-compatible") || strings.Contains(readAll(paths), "VersionTLS13") || len(back.LedgerAfter) != 0 {
		t.Errorf("%v %s", err, readAll(paths))
	}
}

func TestARefusedChangeCarriesNoWrites(t *testing.T) {
	for _, text := range []string{"tls:\n  options:\n    default: &o {minVersion: VersionTLS12}\n    x: *o\n", "tls: {options: {default: x}}\n"} {
		env, paths := pqTestEnv(t, text, pqRouteFile)
		res, _, err := PQOnly(env, PQOnlyInput{Names: []string{"X25519MLKEM768"}, Keep: []string{"tm"}})
		if err == nil && (res.Status == 200 || res.Writes()) {
			t.Errorf("%s: %+v", text, res)
		}
		if err == nil {
			res.Apply()
		}
		if got := readAll(paths); !strings.Contains(got, text) || strings.Contains(got, "tm-compatible") {
			t.Errorf("written: %s", got)
		}
	}
}

func TestOnlyTheAllowedKeysMayChange(t *testing.T) {
	parse := func(text string) *Dict {
		p, err := ParseText("a.yml", text)
		if err != nil || p.Broken() {
			t.Fatal(text, err)
		}
		return p.Display
	}
	const base = "http: {routers: {a: {rule: r, tls: {certResolver: x}}}}\ntls: {options: {default: {sniStrict: true}, o: {minVersion: V}}}\n"
	for text, want := range map[string]bool{
		base: true,
		"http: {routers: {a: {rule: r, tls: {certResolver: x, options: tm-compatible}}}}\ntls: {options: {default: {sniStrict: true, minVersion: a, curvePreferences: [b]}, o: {minVersion: V}, tm-compatible: {}}}\n": true,
		strings.Replace(base, "sniStrict: true", "sniStrict: false", 1):      false,
		strings.Replace(base, "sniStrict: true", "", 1):                      false,
		strings.Replace(base, "o: {minVersion: V}", "o: {minVersion: W}", 1): false,
		strings.Replace(base, "certResolver: x", "certResolver: y", 1):       false,
		strings.Replace(base, "rule: r", "rule: q", 1):                       false,
		base + "tcp: {routers: {x: {rule: r}}}\n":                            false,
	} {
		if got := pqSame(parse(base), parse(text), nil); got != want {
			t.Errorf("%v: %s", got, text)
		}
	}
}

func TestTheDiffShowsParentsOnly(t *testing.T) {
	var b strings.Builder
	for _, l := range LineDiff("http:\n  secret: abc\n  x: 1\ntls:\n  options:\n    a: 1\n    b: 2\n", "http:\n  secret: abc\n  x: 1\ntls:\n  options:\n    a: 1\n    b: 3\n    c: 4\n", 50) {
		b.WriteString(l.Kind + l.Text + "\n")
	}
	if b.String() != " tls:\n   options:\ngap\n-    b: 2\n+    b: 3\n+    c: 4\n" {
		t.Errorf("%s", b.String())
	}
	if got := LineDiff("", "a: 1\n", 50); len(got) != 1 || got[0].Kind != "+" {
		t.Errorf("%v", got)
	}
	if got := LineDiff("", strings.Repeat("a: 1\n", 900), 50); len(got) != 51 || got[50].Kind != "gap" {
		t.Errorf("%d", len(got))
	}
}
