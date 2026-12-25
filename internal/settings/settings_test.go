package settings

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/localetest"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

type golden struct {
	Compiled []string          `json:"compiled"`
	Changes  []json.RawMessage `json:"changes"`
	Merges   []json.RawMessage `json:"merges"`
	Cases    []struct {
		Name       string `json:"name"`
		Input      string `json:"input"`
		Key        string `json:"key"`
		Load       string `json:"load"`
		Defaults   bool   `json:"defaults"`
		Unreadable bool   `json:"unreadable"`
		Writes     []struct {
			Changes int    `json:"changes"`
			Mode    string `json:"mode"`
			Out     string `json:"out"`
		} `json:"writes"`
	} `json:"cases"`
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "golden.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func localeCopy(t *testing.T, _ []string) string {
	t.Helper()
	return localetest.Dir(t)
}

func newStore(t *testing.T, cat *i18n.Catalogs, key string) *Store {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"OTP_ENCRYPTION_KEY": key}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	return &Store{
		Path:     filepath.Join(dir, "manager.yml"),
		Env:      lookup,
		Secrets:  &auth.Secrets{ConfigDir: dir, Getenv: func(k string) string { return env[k] }},
		Catalogs: cat,
	}
}

var tokenRe = regexp.MustCompile(`gAAAAA[A-Za-z0-9_\-=]+`)

func normalize(t *testing.T, text, key string) string {
	f, err := auth.NewFernet(key)
	if err != nil {
		t.Fatal(err)
	}
	return tokenRe.ReplaceAllStringFunc(text, func(tok string) string {
		p, err := f.Decrypt(tok)
		if err != nil {
			return "UNREADABLE"
		}
		return "ENC(" + string(p) + ")"
	})
}

func TestSettingsMatchV1(t *testing.T) {
	old := newChannelID
	newChannelID = func() string { return "ch_fixed00" }
	defer func() { newChannelID = old }()
	g := loadGolden(t)
	cat := i18n.Load(localeCopy(t, g.Compiled))
	changes := make([]yamlrt.Map, len(g.Changes))
	for i, raw := range g.Changes {
		v, err := yamlrt.DecodeJSON(raw)
		if err != nil {
			t.Fatal(err)
		}
		changes[i] = FromJSON(v).(yamlrt.Map)
	}
	fails, kept := 0, 0
	for _, c := range g.Cases {
		s := newStore(t, cat, c.Key)
		os.WriteFile(s.Path, []byte(c.Input), 0o600)
		loaded := s.Load()
		if got := pyJSON(loaded); got != c.Load {
			t.Errorf("%s load:\n got %s\nwant %s", c.Name, firstDiff(got, c.Load), firstDiff(c.Load, got))
			fails++
		}
		if (s.Unreadable() != "") != (c.Defaults || c.Unreadable) {
			t.Errorf("%s: unreadable %q, v1 %v %v", c.Name, s.Unreadable(), c.Defaults, c.Unreadable)
			fails++
		}
		for _, w := range c.Writes {
			os.WriteFile(s.Path, []byte(c.Input), 0o600)
			var err error
			if w.Mode == "merge" {
				m, _ := yamlrt.DecodeJSON(g.Merges[w.Changes])
				mm := FromJSON(m).(yamlrt.Map)
				before, _ := mm.Get("before")
				after, _ := mm.Get("after")
				err = s.MergeDicts(before.(yamlrt.Map), after.(yamlrt.Map))
			} else if w.Mode == "update" {
				err = s.Update(changes[w.Changes])
			} else {
				_, err = s.BumpSessionEpoch(changes[w.Changes])
			}
			got := ""
			if err != nil {
				got = "ERROR"
			} else {
				b, _ := os.ReadFile(s.Path)
				got = normalize(t, string(b), c.Key)
			}
			if c.Defaults || c.Unreadable {
				var refused *UnreadableError
				if b, _ := os.ReadFile(s.Path); !errors.As(err, &refused) || string(b) != c.Input {
					t.Errorf("%s %s %d: a file nobody can use is not kept: %v", c.Name, w.Mode, w.Changes, err)
					fails++
				}
				kept++
				continue
			}
			want := w.Out
			if strings.HasPrefix(want, "ERROR") {
				want = "ERROR"
			}
			if got != want && !v1form.Same(got, want) {
				t.Errorf("%s %s %d:\n got %s\nwant %s", c.Name, w.Mode, w.Changes, firstDiff(got, want), firstDiff(want, got))
				fails++
			}
		}
		if fails > 20 {
			t.Fatal("too many differences")
		}
	}
	if kept < 100 {
		t.Errorf("only %d writes on unreadable files", kept)
	}
}

func firstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	start := max(0, i-60)
	end := min(len(a), i+80)
	return strconv.Quote(a[start:end])
}

func pyJSON(v any) string {
	var b strings.Builder
	writeJSON(&b, v)
	return b.String()
}

func writeJSON(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		enc, _ := json.Marshal(x)
		s := string(enc)
		s = strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&", `\u2028`, "\u2028", `\u2029`, "\u2029").Replace(s)
		b.WriteString(s)
	case int64:
		b.WriteString(strconv.FormatInt(x, 10))
	case json.Number:
		b.WriteString(string(x))
	case float64:
		switch {
		case math.IsNaN(x):
			b.WriteString("NaN")
		case math.IsInf(x, 1):
			b.WriteString("Infinity")
		case math.IsInf(x, -1):
			b.WriteString("-Infinity")
		default:
			b.WriteString(pyFloatRepr(x))
		}
	case pyDate:
		writeJSON(b, x.Text)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, e)
		}
		b.WriteByte(']')
	case yamlrt.Map:
		b.WriteByte('{')
		for i, it := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(b, it.Key)
			b.WriteByte(':')
			writeJSON(b, it.Value)
		}
		b.WriteByte('}')
	default:
		b.WriteString(strconv.Quote(pyStr(v)))
	}
}

func TestARefusedAddressIsLoggedWithoutItsLogin(t *testing.T) {
	var out bytes.Buffer
	if got := SafeAPIURLTo("u:APISECRET@traefik:8080", log.New(&out, "", 0)); got != "" || strings.Contains(out.String(), "APISECRET") || !strings.Contains(out.String(), "***@traefik:8080") {
		t.Errorf("%q %s", got, out.String())
	}
}
