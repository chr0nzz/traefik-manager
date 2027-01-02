package routesapi

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pqlog"
)

const pqNoted = `managed_middlewares:
  "pq::default": {kind: post-quantum-only, keep: [tm], hosts: [tm.test], strict: true, file: dynamic.yml, made: true, names: [X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024, MLKEM1024], minVersion: "", curvePreferences: [], sites: [films, music, photos, wishes, news, calls], old: {}}
`

func familyGate(t *testing.T) (*entityGate, *pqTraefik) { t.Helper(); return familyOf(t, true) }

func familyOf(t *testing.T, one bool) (*entityGate, *pqTraefik) {
	t.Helper()
	all := map[string]string{"films": "compatible", "music": "compatible", "photos": "compatible", "wishes": "compatible", "news": "tm-compatible", "calls": "tm-compatible", "door": "", "shop": ""}
	tm := "tm-compatible"
	if one {
		all["news"], all["calls"], tm = "compatible", "compatible", "compatible"
	}
	text := "http:\n  routers:\n    tm: {rule: \"Host(`tm.test`)\", entryPoints: [websecure], service: s, tls: {options: tm-compatible}}\n"
	live := []any{liveRouter("tm@file", "Host(`tm.test`)", tm+"@file")}
	for name, profile := range all {
		options, lived := "", ""
		if profile != "" {
			options, lived = "options: "+profile, profile+"@file"
		}
		text += fmt.Sprintf("    %s: {rule: \"Host(`%s.test`)\", entryPoints: [websecure], service: z, tls: {%s}}\n", name, name, options)
		live = append(live, liveRouter(name+"@file", "Host(`"+name+".test`)", lived))
	}
	text += "tls:\n  options:\n    compatible: {minVersion: VersionTLS12}\n    tm-compatible: {minVersion: VersionTLS12}\n    default:\n      minVersion: VersionTLS13\n      curvePreferences:\n        - X25519MLKEM768\n        - SecP256r1MLKEM768\n        - SecP384r1MLKEM1024\n        - MLKEM1024\n"
	if one {
		text = strings.Replace(strings.ReplaceAll(text, "options: tm-compatible", "options: compatible"), "    tm-compatible: {minVersion: VersionTLS12}\n", "", 1)
	}
	h, tr := pqGate(t, text, "http: {}\n")
	raw, _ := os.ReadFile(h.settings)
	os.WriteFile(h.settings, append(raw, []byte(pqNoted+"oidc_enabled: true\noidc_provider_url: https://door.test\n")...), 0o600)
	now := time.Now()
	h.api.Now = func() time.Time { return now }
	tr.routers = map[string][]any{"http": live}
	tr.address = ":" + strings.Split(tlsServer(t, nil, thisTM), ":")[1]
	counts := pqlog.NewDaily()
	day := now.UTC().Format(time.DateOnly)
	counts.Days[day] = map[string]*pqlog.RouteDay{
		"door@file": {Classic: 3, Away: map[string]*pqlog.Device{"chrome/windows": {N: 3, OK: true, Real: 90}}},
		"shop@file": {Classic: 1, Home: map[string]*pqlog.Device{"roku": {N: 1, OK: true}}}}
	h.api.Days = &pqlog.Store{Path: filepath.Join(t.TempDir(), pqlog.StoreName)}
	if err := h.api.Days.Put("", counts, now); err != nil {
		t.Fatal(err)
	}
	return h, tr
}

func (a pqAnswer) kept() (ids []string) {
	for _, r := range a.Rows {
		if r.Keep {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

func list2any(ids []string) (out []any) {
	for _, id := range ids {
		out = append(out, id)
	}
	return out
}

func TestTheListShowsWhatIsInPlace(t *testing.T) {
	h, tr := familyGate(t)
	before, notes := h.files(), h.manager()
	_, card, raw := h.pq("GET", "", nil)
	six := []string{"calls@file", "films@file", "music@file", "news@file", "photos@file", "wishes@file"}
	if card.State != "on" || !slices.Equal(card.kept(), six) || h.files() != before || h.manager() != notes {
		t.Fatalf("after the update: %v\n%s", card.kept(), raw)
	}
	door, shop := card.row("door@file"), card.row("shop@file")
	if !door.Listed || !door.SignIn || len(door.Seen) != 1 || !shop.Listed || len(shop.Seen) != 1 {
		t.Errorf("a device is only a hint: %+v %+v", door, shop)
	}
	if _, same, raw := h.step("look", list2any(six)); same.Next || len(same.Changes) != 0 || len(same.Opens)+len(same.Closes) != 0 {
		t.Errorf("nothing to change: %s", raw)
	}
	if h.must("prepare", list2any(six)); h.files() != before || h.manager() != notes {
		t.Errorf("nothing to change writes nothing\n%s", h.manager())
	}

	open := append(slices.Clone(six), "shop@file")
	if _, look, raw := h.step("look", list2any(open)); strings.Join(look.Opens, " ") != "shop" || len(look.Closes) != 0 || !look.On {
		t.Errorf("%s", raw)
	}
	h.must("prepare", list2any(open))
	tr.profile("shop@file", "compatible@file")
	if _, card, raw = h.pq("GET", "", nil); !slices.Equal(card.kept(), []string{"calls@file", "films@file", "music@file", "news@file", "photos@file", "shop@file", "wishes@file"}) {
		t.Errorf("saved with an opened site, opened again: %v\n%s", card.kept(), raw)
	}
	less := slices.DeleteFunc(slices.Clone(open), func(id string) bool { return id == "films@file" })
	if _, look, raw := h.step("look", list2any(less)); strings.Join(look.Closes, " ") != "films" || len(look.Opens) != 0 {
		t.Errorf("%s", raw)
	}
	h.must("on", list2any(less))
	tr.profile("films@file", "")
	h.must("confirm", nil)
	h.must("off", nil)
	if _, card, raw = h.pq("GET", "", nil); card.State != "off" || slices.Contains(card.kept(), "films@file") || slices.Contains(card.kept(), "door@file") || len(card.kept()) != 6 {
		t.Errorf("remembered after it was turned off: %v\n%s", card.kept(), raw)
	}
}

func TestSuggestionsAreOnlyForTheFirstTime(t *testing.T) {
	h, _ := homeGate(t)
	now := h.api.Now()
	counts := pqlog.NewDaily()
	counts.Days[now.UTC().Format(time.DateOnly)] = map[string]*pqlog.RouteDay{
		"zebra@file": {Classic: 4, Away: map[string]*pqlog.Device{"chrome/windows": {N: 4, OK: true, Real: 4}}}}
	h.api.Days = &pqlog.Store{Path: filepath.Join(t.TempDir(), pqlog.StoreName)}
	h.api.Days.Put("", counts, now)
	if _, card, raw := h.pq("GET", "", nil); card.row("zebra@file").Keep || card.row("zebra@file").Listed {
		t.Errorf("four requests from the internet are no device: %s", raw)
	}
	counts.Days[now.UTC().Format(time.DateOnly)]["zebra@file"].Away["chrome/windows"].Real = 20
	h.api.Days.Put("", counts, now)
	if _, card, raw := h.pq("GET", "", nil); !card.row("zebra@file").Keep {
		t.Errorf("a device that really uses it: %s", raw)
	}
}

func TestTraefikManagerCanBeStrict(t *testing.T) {
	h, tr := familyGate(t)
	before := h.files()
	var lines []string
	h.api.LogLines = func(*gate.Call, int64) ([]string, bool) { return lines, true }
	mark := func(curve string) string {
		_, made, _ := h.pq("GET", "?mark=new", nil)
		h.pq("GET", "?mark="+made.Mark, nil)
		lines = []string{`{"RequestPath":"/api/post-quantum-only?mark=` + made.Mark + `","TLSCurve":"` + curve + `"}`}
		return made.Mark
	}
	_, card, raw := h.pq("GET", "?hostname=tm.test", nil)
	if !card.Tm.Can || card.Tm.Strict {
		t.Fatalf("it is offered here and stands on open: %s", raw)
	}
	open := list2any(card.kept())
	strict := []any{"tmStrict", true, "hostname", "tm.test"}
	_, look, raw := h.step("look", open, strict...)
	if strings.Join(look.Closes, " ") != "Traefik Manager" || !look.Reopens || !look.Next || !look.Here {
		t.Fatalf("%s", raw)
	}
	h.must("prepare", open, strict...)
	tr.profile("tm@file", "")
	_, card, raw = h.pq("GET", "?hostname=tm.test", nil)
	if card.State != "off" || !card.Wait || !card.Reopened || card.Left != 0 || !card.Tm.Strict {
		t.Fatalf("all open, nothing counts yet: %s", raw)
	}
	for _, sent := range []string{"", mark("X25519")} {
		if code, got, raw := h.step("on", open, "hostname", "tm.test", "tmStrict", true, "seen", look.Seen, "mark", sent); code != 409 || got.Code != "not_proven" {
			t.Errorf("an old browser closed TM: %d %s", code, raw)
		}
	}
	h.must("on", open, "hostname", "tm.test", "tmStrict", true, "mark", mark("X25519MLKEM768"))
	if _, card, raw = h.pq("GET", "?hostname=tm.test", nil); card.State != "on" || card.Left == 0 || !card.Prove || !card.Tm.Strict {
		t.Fatalf("%s", raw)
	}
	for _, sent := range []string{"", mark("X25519")} {
		if code, got, raw := h.step("confirm", nil, "hostname", "tm.test", "mark", sent); code != 409 || got.Code != "not_proven" {
			t.Errorf("an old browser confirmed: %d %s", code, raw)
		}
	}
	h.must("back", nil)
	tr.profile("tm@file", "compatible@file")
	if _, card, raw = h.pq("GET", "?hostname=tm.test", nil); squeezed(h.files()[0]) != squeezed(before[0]) || card.State != "on" || card.Tm.Strict || card.Left != 0 {
		t.Fatalf("as before: %s\n%s", raw, h.files()[0])
	}
	h.must("prepare", open, strict...)
	tr.profile("tm@file", "")
	h.must("on", open, "hostname", "tm.test", "tmStrict", true, "mark", mark("X25519MLKEM768"))
	h.must("confirm", nil, "hostname", "tm.test", "mark", mark("X25519MLKEM768"))
	if _, card, raw = h.pq("GET", "?hostname=tm.test", nil); card.Left != 0 || !card.Tm.Strict || !card.Tm.Can || card.Tm.State != "keep" {
		t.Errorf("%s", raw)
	}
	if w := h.saveTLS(map[string]any{"name": "compatible", "originalName": "compatible", "configFile": "dynamic.yml", "minVersion": "VersionTLS12", "sniStrict": true}); w.Code != 200 {
		t.Errorf("the guard rests: %d %s", w.Code, w.Body)
	}
}

func TestTraefikManagerStaysOpenWhenNobodyCouldConfirm(t *testing.T) {
	for name, change := range map[string]func(h *entityGate, tr *pqTraefik){
		"the log is not JSON": func(h *entityGate, _ *pqTraefik) {
			h.api.PqCount = func(*gate.Call, string) []byte { return []byte(`{"known":false,"reason":"not_json"}`) }
		},
	} {
		h, tr := familyGate(t)
		change(h, tr)
		_, card, raw := h.pq("GET", "?hostname=tm.test", nil)
		if card.Tm.Can || card.Tm.No == "" {
			t.Errorf("%s: %s", name, raw)
		}
		before := h.files()
		if code, got, raw := h.step("look", list2any(card.kept()), "hostname", "tm.test", "tmStrict", true); code != 409 || got.Code != "tm_open" || h.files() != before {
			t.Errorf("%s: %d %s", name, code, raw)
		}
	}
}

func TestARouteOpenedByHandCountsAsOpen(t *testing.T) {
	h, tr := familyGate(t)
	_, card, _ := h.pq("GET", "", nil)
	open, strict := card.Open, card.Strict
	file := filepath.Join(filepath.Dir(h.settings), "dynamic.yml")
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(h.files()[0], "Host(`shop.test`)\", entryPoints: [websecure], service: z, tls: {}", "Host(`shop.test`)\", entryPoints: [websecure], service: z, tls: {options: compatible}", 1)
	os.WriteFile(file, []byte(text), 0o644)
	tr.profile("shop@file", "compatible@file")
	before, notes := h.files(), h.manager()
	_, card, raw := h.pq("GET", "", nil)
	if r := card.row("shop@file"); !r.Keep || !r.Listed || !r.Can || r.State != "open" || fmt.Sprint(card.Open) != fmt.Sprint(open.(float64)+1) || card.Strict != strict-1 {
		t.Fatalf("%s", raw)
	}
	if h.must("prepare", list2any(card.kept())); h.files() != before {
		t.Errorf("saved without a change: %s", h.files()[0])
	}
	if _, look, raw := h.step("look", list2any(card.kept())); len(look.Opens)+len(look.Closes)+len(look.Changes) != 0 || h.manager() != notes && !strings.Contains(h.manager(), "shop") {
		t.Errorf("%s\n%s", raw, h.manager())
	}
	h.must("off", nil)
	if _, card, raw = h.pq("GET", "", nil); !card.row("shop@file").Keep {
		t.Errorf("after it was turned off: %s", raw)
	}
}

func TestTheUpdateChangesNothingAndTheNextSaveLeavesOneProfile(t *testing.T) {
	h, tr := familyOf(t, false)
	before, notes := h.files(), h.manager()
	_, card, raw := h.pq("GET", "?hostname=tm.test", nil)
	if card.State != "on" || len(card.kept()) != 6 || h.files() != before || h.manager() != notes {
		t.Fatalf("%s", raw)
	}
	open := list2any(card.kept())
	_, look, raw := h.step("look", open, "hostname", "tm.test")
	if strings.Join(look.Merged, " ") != "calls news tm" || look.Profile != "compatible" || look.Instead != "" || !look.Next || !look.Here || len(look.Opens)+len(look.Closes) != 0 {
		t.Fatalf("%s", raw)
	}
	move := func(profile string) {
		for _, name := range []string{"calls", "news", "tm"} {
			tr.profile(name+"@file", profile+"@file")
		}
	}
	h.must("prepare", open, "hostname", "tm.test")
	move("compatible")
	if _, card, raw = h.pq("GET", "?hostname=tm.test", nil); card.State != "on" || !card.Undo || card.Left != 0 || len(card.kept()) != 6 {
		t.Errorf("%s", raw)
	}
	h.must("on", open, "hostname", "tm.test")
	if _, card, raw = h.pq("GET", "?hostname=tm.test", nil); card.Left == 0 || card.Undo {
		t.Errorf("%s", raw)
	}
	h.must("back", nil)
	move("tm-compatible")
	if squeezed(h.files()[0]) != squeezed(before[0]) {
		t.Errorf("no answer, as before:\n%s", h.files()[0])
	}
	h.must("prepare", open, "hostname", "tm.test")
	move("compatible")
	h.must("on", open, "hostname", "tm.test")
	h.must("confirm", nil, "hostname", "tm.test")
	if text := h.files()[0]; strings.Contains(text, "options: tm-compatible") || strings.Count(text, "options: compatible") != 7 {
		t.Errorf("%s", text)
	}
	if w := h.saveTLS(map[string]any{"name": "mine", "originalName": "compatible", "configFile": "dynamic.yml", "minVersion": "VersionTLS12"}); w.Code != 409 || !strings.Contains(w.Body.String(), "compatible") {
		t.Errorf("the profile in use is renamed: %d %s", w.Code, w.Body)
	}
}
