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

func pqRun(t *testing.T, env *EditEnv, in PQOnlyInput) *PQOnlyPlan {
	t.Helper()
	res, plan, err := PQOnly(env, in)
	if err != nil || res.Status != 200 {
		t.Fatalf("%s: %v %+v", in.Do, err, res)
	}
	if err := res.Apply(); err != nil {
		t.Fatal(err)
	}
	if res.SaveLedger {
		env.Ledger = res.LedgerAfter
	}
	return plan
}

func TestFourStepsAndNothingInBetween(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, pqRouteFile2)
	before := readAll(paths)
	keep := PQOnlyInput{Do: PQKeep, Keep: []string{"c", "tm", "tm2"}}
	strict := PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}}
	res, _, err := PQOnly(env, keep)
	if err != nil || len(res.writes) != 3 || !strings.Contains(string(res.writes[0].data), "tm-compatible:") || !strings.Contains(string(res.writes[0].data), "options: tm-compatible") {
		t.Fatalf("the profile comes with its first route: %v %+v", err, res)
	}
	for i := range res.writes {
		res, _, _ := PQOnly(env, keep)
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
	pqRun(t, env, keep)
	kept := readAll(paths)
	if strings.Contains(kept, "VersionTLS13") || strings.Count(kept, "options: tm-compatible") != 3 {
		t.Fatalf("step 1: %s", kept)
	}
	res, _, _ = PQOnly(env, strict)
	if len(res.writes) != 1 || res.writes[0].path != paths[0] {
		t.Errorf("the switch writes one file: %+v", res.writes)
	}
	pqRun(t, env, strict)
	on := readAll(paths)
	if strings.Count(on, "options: tm-compatible") != 3 || !strings.Contains(on, "VersionTLS13") {
		t.Fatalf("step 2: %s", on)
	}
	pqRun(t, env, PQOnlyInput{Do: PQPreferred})
	if now := readAll(paths); strings.Join(strings.Fields(now), " ") != strings.Join(strings.Fields(kept), " ") || pqRow(env.Ledger, "") == nil {
		t.Errorf("going back touches the routes or forgets them:\n%s", now)
	}
	pqRun(t, env, PQOnlyInput{Do: PQUnkeep})
	if now := readAll(paths); strings.Contains(now, "tm-compatible") || len(env.Ledger) != 0 {
		t.Errorf("clean-up: %s", now)
	}
}

func TestStoppedBetweenTwoFiles(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile, pqRouteFile2)
	keep := PQOnlyInput{Do: PQKeep, Keep: []string{"c", "tm", "tm2"}}
	res, _, _ := PQOnly(env, keep)
	env.Ledger = res.LedgerAfter
	os.WriteFile(res.writes[0].path, res.writes[0].data, 0o644)
	if text := readAll(paths); strings.Count(text, "options: tm-compatible") != 1 || strings.Count(text, "tm-compatible:") != 1 {
		t.Fatalf("%s", text)
	}
	pqRun(t, env, keep)
	if text := readAll(paths); strings.Count(text, "options: tm-compatible") != 3 || strings.Count(text, "tm-compatible:") != 1 {
		t.Errorf("a second try finishes it:\n%s", text)
	}
	pqRun(t, env, PQOnlyInput{Do: PQUnkeep})
	if text := readAll(paths); strings.Contains(text, "tm-compatible") {
		t.Errorf("%s", text)
	}
}

func TestKeysInAnotherCase(t *testing.T) {
	env, paths := pqTestEnv(t, "tls:\n  options:\n    default:\n      minversion: VersionTLS12\n      CurvePreferences: [X25519]\n")
	pqRun(t, env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}})
	if text := readAll(paths); !strings.Contains(text, "minversion: VersionTLS13") || strings.Contains(text, "minVersion") || strings.Contains(text, "curvePreferences") || strings.Contains(text, "- X25519\n") {
		t.Fatalf("%s", text)
	}
	pqRun(t, env, PQOnlyInput{Do: PQPreferred})
	if text := readAll(paths); !strings.Contains(text, "minversion: VersionTLS12") || !strings.Contains(text, "X25519") || strings.Contains(text, "MLKEM") {
		t.Errorf("%s", text)
	}
	for _, text := range []string{"tls: {options: {default: {minversion: a, minVersion: b}}}\n", "TLS: {options: {default: {}}}\n", "tls: {Options: {default: {}}}\n"} {
		env, paths := pqTestEnv(t, text)
		if res, _, err := PQOnly(env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}}); err == nil && res.Status == 200 || readAll(paths) != "a.yml\n"+text {
			t.Errorf("%s: %+v", text, res)
		}
	}
}

func TestWithoutTheNote(t *testing.T) {
	env, paths := pqTestEnv(t, pqDefaultFile, pqRouteFile)
	pqRun(t, env, PQOnlyInput{Do: PQKeep, Keep: []string{"tm"}})
	pqRun(t, env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}})
	env.Ledger = yamlrt.Map{}
	for _, do := range []string{PQPreferred, PQUnkeep} {
		if res, _, err := PQOnly(env, PQOnlyInput{Do: do}); err != nil || res.Status != 409 || res.Body["code"] != PQNeedsForm {
			t.Errorf("%s does not ask: %v %+v", do, err, res)
		}
		pqRun(t, env, PQOnlyInput{Do: do, Force: true})
	}
	if text := readAll(paths); strings.Contains(text, "VersionTLS13") || strings.Contains(text, "tm-compatible") || !strings.Contains(text, "sniStrict: true") {
		t.Errorf("something stays: %s", text)
	}
}

func TestTheOpenProfileMadeLateIsStillOpen(t *testing.T) {
	env, paths := pqTestEnv(t, "tls: {options: {default: {minVersion: VersionTLS12, clientAuth: {clientAuthType: RequireAnyClientCert}}}}\n", pqRouteFile)
	pqRun(t, env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}})
	pqRun(t, env, PQOnlyInput{Do: PQKeep, Keep: []string{"tm"}})
	text := readAll(paths)
	open := text[strings.Index(text, "tm-compatible:"):]
	if strings.Contains(open, "MLKEM") || !strings.Contains(open, "VersionTLS12") || !strings.Contains(open, "RequireAnyClientCert") {
		t.Errorf("%s", text)
	}
}

func TestARefusedChangeCarriesNoWrites(t *testing.T) {
	for _, text := range []string{"tls:\n  options:\n    default: &o {minVersion: VersionTLS12}\n    x: *o\n", "tls: {options: {default: x}}\n"} {
		env, paths := pqTestEnv(t, text, pqRouteFile)
		res, _, err := PQOnly(env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}})
		if err == nil && (res.Status == 200 || res.Writes()) {
			t.Errorf("%s: %+v", text, res)
		}
		if err == nil {
			res.Apply()
		}
		if got := readAll(paths); !strings.Contains(got, text) {
			t.Errorf("written: %s", got)
		}
	}
}

func TestCommentsStay(t *testing.T) {
	env, paths := pqTestEnv(t, "tls:\n  options:\n    default:\n      sniStrict: true  # one\n", "http:\n  routers:\n    tm:\n      rule: r  # two\n      service: s\n      tls: {}  # three\n")
	before := readAll(paths)
	pqRun(t, env, PQOnlyInput{Do: PQKeep, Keep: []string{"tm"}})
	if text := readAll(paths); !strings.Contains(text, "# two") || !strings.Contains(text, "# three") {
		t.Errorf("%s", text)
	}
	pqRun(t, env, PQOnlyInput{Do: PQStrict, Names: []string{"X25519MLKEM768"}})
	pqRun(t, env, PQOnlyInput{Do: PQPreferred})
	pqRun(t, env, PQOnlyInput{Do: PQUnkeep})
	if text := readAll(paths); strings.Join(strings.Fields(text), " ") != strings.Join(strings.Fields(before), " ") {
		t.Errorf("%s", text)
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
