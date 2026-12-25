package localetest

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const domain = "messages"

type message struct {
	Context *string `json:"ctx"`
	ID      string  `json:"id"`
	Plural  *string `json:"plural"`
	Browser bool    `json:"browser"`
}

type language struct {
	PluralForms string            `json:"plural_forms"`
	Texts       []json.RawMessage `json:"texts"`
}

type frozen struct {
	Linguas   string              `json:"linguas"`
	Messages  []message           `json:"messages"`
	Languages map[string]language `json:"languages"`
}

func Dir(t testing.TB) string {
	t.Helper()
	f, err := os.Open(filepath.Join(Root(t), "internal", "localetest", "testdata", "locale.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var v frozen
	if err := json.NewDecoder(zr).Decode(&v); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(path, text string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "LINGUAS"), v.Linguas)
	write(filepath.Join(dir, domain+".pot"), catalogue(t, v.Messages, language{}))
	for name, l := range v.Languages {
		write(filepath.Join(dir, name, "LC_MESSAGES", domain+".po"), catalogue(t, v.Messages, l))
	}
	return dir
}

var started, _ = os.Getwd()

func Root(t testing.TB) string {
	t.Helper()
	dir := started
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			t.Fatal("no go.mod above the test")
		}
		dir = up
	}
}

func catalogue(t testing.TB, messages []message, l language) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("msgid \"\"\nmsgstr \"\"\n\"Content-Type: text/plain; charset=utf-8\\n\"\n")
	if l.PluralForms != "" {
		b.WriteString(quote("Plural-Forms: "+l.PluralForms+"\n") + "\n")
	}
	for i, m := range messages {
		b.WriteString("\n")
		if m.Browser {
			b.WriteString("#. Used in the browser\n")
		}
		if m.Context != nil {
			b.WriteString("msgctxt " + quote(*m.Context) + "\n")
		}
		b.WriteString("msgid " + quote(m.ID) + "\n")
		text, forms := "", []string{"", ""}
		if l.Texts != nil && string(l.Texts[i]) != "null" {
			var into any = &text
			if m.Plural != nil {
				into = &forms
			}
			if err := json.Unmarshal(l.Texts[i], into); err != nil {
				t.Fatal(err)
			}
		}
		if m.Plural == nil {
			b.WriteString("msgstr " + quote(text) + "\n")
			continue
		}
		b.WriteString("msgid_plural " + quote(*m.Plural) + "\n")
		for n, form := range forms {
			fmt.Fprintf(&b, "msgstr[%d] %s\n", n, quote(form))
		}
	}
	return b.String()
}

var escapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`, "\r", `\r`)

func quote(s string) string { return `"` + escapes.Replace(s) + `"` }
