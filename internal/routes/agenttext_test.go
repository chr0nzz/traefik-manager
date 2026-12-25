package routes

import (
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type agentTextCase struct {
	Name  string  `json:"name"`
	Text  string  `json:"text"`
	Value any     `json:"value"`
	Dump  *string `json:"dump"`
	Leak  bool    `json:"leak"`
	Error string  `json:"error"`
}

func agentTextCases(t *testing.T) []agentTextCase {
	t.Helper()
	path := filepath.Join("testdata", "agenttext.json.gz")
	if p := os.Getenv("TM_AGENTTEXT_FILE"); p != "" {
		path = p
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Cases []agentTextCase `json:"cases"`
	}
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v.Cases
}

func tagged(v any) any {
	switch x := v.(type) {
	case *Dict:
		items := []any{}
		for _, k := range x.Keys {
			items = append(items, []any{k, tagged(x.M[k])})
		}
		return map[string]any{"m": items}
	case []any:
		items := []any{}
		for _, e := range x {
			items = append(items, tagged(e))
		}
		return map[string]any{"l": items}
	case int64:
		return map[string]any{"i": strconv.FormatInt(x, 10)}
	case float64:
		return map[string]any{"f": strconv.FormatFloat(x, 'f', -1, 64)}
	}
	return v
}

func canon(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var leaked = regexp.MustCompile(`__TM_TPL_[0-9a-f]{16}_([0-9a-f]+)__`)

func unleak(t *testing.T, s string) string {
	t.Helper()
	return leaked.ReplaceAllStringFunc(s, func(m string) string {
		b, err := hex.DecodeString(leaked.FindStringSubmatch(m)[1])
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	})
}

func dumpAgentText(f AgentFile) (shown string, ok bool) {
	var err error
	func() {
		defer guard(&err, nil)
		_, shown = agentText(f.file)
	}()
	return shown, err == nil
}

func TestAgentTextMatchesV1(t *testing.T) {
	left := map[string]int{}
	equal, fixed := 0, 0
	for _, c := range agentTextCases(t) {
		f, err := LoadAgentFile(context.Background(), NewBudget(), "f.yml", c.Text)
		if err != nil {
			kind := strings.SplitN(c.Name, "-", 2)[0]
			if c.Error != "" {
				kind += ", unreadable"
			}
			left[kind]++
			continue
		}
		if f.file.problem != c.Error {
			t.Errorf("%s: refused with %q, v1 %q\n%s", c.Name, f.file.problem, c.Error, c.Text)
			continue
		}
		if c.Error != "" {
			equal++
			continue
		}
		if got, want := canon(t, tagged(f.file.data)), canon(t, c.Value); got != want {
			t.Errorf("%s: value\n got %s\nwant %s\n%s", c.Name, got, want, c.Text)
			continue
		}
		shown, ok := dumpAgentText(f)
		if !ok {
			left["dump-"+c.Name]++
			continue
		}
		want := *c.Dump
		if c.Leak {
			fixed++
			want = unleak(t, want)
		}
		if shown != want {
			t.Errorf("%s: dump\n--- text\n%s--- got\n%s--- want\n%s", c.Name, c.Text, shown, want)
			continue
		}
		equal++
	}
	t.Logf("equal %d, of them %d with templates in comments, not answered %v", equal, fixed, left)
}
