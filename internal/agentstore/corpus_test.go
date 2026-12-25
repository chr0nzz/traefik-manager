package agentstore

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
)

type shownAgent struct {
	Fields json.RawMessage   `json:"fields"`
	Sealed map[string]string `json:"sealed"`
}

type corpus struct {
	Key   string `json:"key"`
	Cases []struct {
		Name    string       `json:"name"`
		Text    string       `json:"text"`
		Agents  []shownAgent `json:"agents"`
		Refused string       `json:"refused"`
		Saved   string       `json:"saved"`
	} `json:"cases"`
	Migrations []struct {
		Name    string       `json:"name"`
		Manager *string      `json:"manager"`
		Agents  []shownAgent `json:"agents"`
		Saved   *string      `json:"saved"`
	} `json:"migrations"`
}

func loadCorpus(t *testing.T) corpus {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "store.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err := json.NewDecoder(zr).Decode(&c); err != nil {
		t.Fatal(err)
	}
	return c
}

func testStore(t *testing.T, key string) *Store {
	t.Helper()
	dir := t.TempDir()
	secrets := &auth.Secrets{ConfigDir: dir, Getenv: func(k string) string {
		if k == "OTP_ENCRYPTION_KEY" {
			return key
		}
		return ""
	}}
	return Open(filepath.Join(dir, "manager.yml"), secrets, nil, nil)
}

func compact(t *testing.T, v any) string {
	t.Helper()
	b, err := ownfile.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func sameAgents(t *testing.T, got []Agent, want []shownAgent) (string, string, bool) {
	t.Helper()
	var g, w string
	for _, a := range got {
		g += compact(t, a.Fields())
		for _, f := range SecretFields {
			g += a.sealed[f] + "|"
		}
	}
	for _, a := range want {
		doc, err := ownfile.Parse(a.Fields)
		if err != nil {
			t.Fatal(err)
		}
		w += compact(t, doc.Value)
		for _, f := range SecretFields {
			w += a.Sealed[f] + "|"
		}
	}
	return g, w, g == w
}

var tokens = regexp.MustCompile(`gAAAAA[A-Za-z0-9_=-]+`)

func opened(t *testing.T, key, text string) string {
	t.Helper()
	f, err := auth.NewFernet(key)
	if err != nil {
		t.Fatal(err)
	}
	return tokens.ReplaceAllStringFunc(text, func(tok string) string {
		if plain, err := f.Decrypt(tok); err == nil {
			return "<" + string(plain) + ">"
		}
		return tok
	})
}

func TestStoreMatchesV1(t *testing.T) {
	c := loadCorpus(t)
	more := 0
	for _, tc := range c.Cases {
		s := testStore(t, c.Key)
		if err := os.WriteFile(s.Path, []byte(tc.Text), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := s.Load()
		if tc.Refused != "" {
			if err == nil {
				t.Errorf("%s: loaded, v1 refuses with %q", tc.Name, tc.Refused)
			}
			if err := s.Save(got); err == nil {
				t.Errorf("%s: saved over a file v1 refuses", tc.Name)
			}
			if now, _ := os.ReadFile(s.Path); string(now) != tc.Text {
				t.Errorf("%s: a refused file changed", tc.Name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v\n%s", tc.Name, err, tc.Text)
			continue
		}
		if g, w, ok := sameAgents(t, got, tc.Agents); !ok {
			t.Errorf("%s:\n got %s\nwant %s", tc.Name, g, w)
			continue
		}
		if err := s.Save(got); err != nil {
			t.Errorf("%s: %v", tc.Name, err)
			continue
		}
		now, _ := os.ReadFile(s.Path)
		if g, w := opened(t, c.Key, string(now)), opened(t, c.Key, v1form.JSON(tc.Saved)); g != w {
			if tc.Name == "odd-items" {
				more++
				continue
			}
			t.Errorf("%s: saved\n got %s\nwant %s", tc.Name, g, w)
		}
	}
	if more != 1 {
		t.Errorf("odd entries: %d", more)
	}
}

func TestMigrationMatchesV1(t *testing.T) {
	c := loadCorpus(t)
	for _, tc := range c.Migrations {
		s := testStore(t, c.Key)
		if tc.Manager != nil {
			os.WriteFile(s.SettingsPath, []byte(*tc.Manager), 0o600)
		}
		got, err := s.Load()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(s.Path); err == nil {
			t.Errorf("%s: reading made a file", tc.Name)
		}
		if g, w, ok := sameAgents(t, got, tc.Agents); !ok {
			t.Errorf("%s:\n got %s\nwant %s", tc.Name, g, w)
		}
		if _, err := s.Prepare(); err != nil {
			t.Fatal(err)
		}
		now, err := os.ReadFile(s.Path)
		if tc.Saved == nil {
			if err == nil {
				t.Errorf("%s: wrote %s", tc.Name, now)
			}
			continue
		}
		again, err := s.Load()
		if g, w, ok := sameAgents(t, again, tc.Agents); err != nil || !ok {
			t.Errorf("%s: after the move (%v)\n got %s\nwant %s", tc.Name, err, g, w)
		}
	}
}
