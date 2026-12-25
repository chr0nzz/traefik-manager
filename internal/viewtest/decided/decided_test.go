package decided

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const recorded = `{"meta": 1, "cases": [{"request": "a", "status": 200, "body": "x"}, {"request": "b", "status": 200, "n": 12345678901234567890}], "rows": [["in", "v1"]]}`

func TestApply(t *testing.T) {
	good := Entry{List: "cases", At: 1, Is: map[string]any{"request": "b"}, Why: "refused", V2: map[string]any{"status": 404}}
	row := Entry{List: "rows", At: 0, Is: map[string]any{"0": "in"}, Why: "masked", V2: map[string]any{"1": "v2"}}
	out, err := Apply([]byte(recorded), []Entry{good, row})
	if err != nil || string(out) != `{"cases":[{"body":"x","request":"a","status":200},{"n":12345678901234567890,"request":"b","status":404}],"meta":1,"rows":[["in","v2"]]}` {
		t.Fatalf("%v %s", err, out)
	}
	for name, c := range map[string]struct {
		change func(*Entry)
		says   string
	}{
		"no reason":     {func(e *Entry) { e.Why = "" }, "needs a reason"},
		"no answer":     {func(e *Entry) { e.V2 = nil }, "needs a reason"},
		"no case named": {func(e *Entry) { e.Is = nil }, "needs a reason"},
		"another case":  {func(e *Entry) { e.At = 0 }, "another case"},
		"past the end":  {func(e *Entry) { e.At = 2 }, "no such case"},
		"another list":  {func(e *Entry) { e.List = "x" }, "no such case"},
		"same as v1":    {func(e *Entry) { e.V2 = map[string]any{"request": "b"} }, "same request"},
		"unknown field": {func(e *Entry) { e.V2 = map[string]any{"stauts": 404} }, "same stauts"},
	} {
		e := good
		c.change(&e)
		if _, err := Apply([]byte(recorded), []Entry{e}); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Apply([]byte(recorded), []Entry{good, good}); err == nil {
		t.Error("the same case twice")
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "views.json")
	os.WriteFile(path, []byte(recorded), 0o600)
	if raw, own, err := Load(path); err != nil || own != nil || string(raw) != recorded {
		t.Fatalf("%v %v %s", err, own, raw)
	}
	os.WriteFile(filepath.Join(filepath.Dir(path), "views-v2.json"), []byte(`[{"list": "cases", "at": 0, "is": {"request": "a"}, "why": "w", "v2": {"body": "y"}}]`), 0o600)
	if raw, own, err := Load(path); err != nil || len(own) != 1 || !strings.Contains(string(raw), `"body":"y"`) {
		t.Fatalf("%v %v %s", err, own, raw)
	}
	os.WriteFile(filepath.Join(filepath.Dir(path), "views-v2.json"), []byte(`[`), 0o600)
	if _, _, err := Load(path); err == nil {
		t.Fatal("a broken list is ignored")
	}
}
