package agentcorpus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Answer struct {
	Do     string            `json:"do"`
	Status int               `json:"status"`
	Header map[string]string `json:"header,omitempty"`
	JSON   any               `json:"json,omitempty"`
	Text   string            `json:"text,omitempty"`
	Sent   []string          `json:"sent,omitempty"`
	Missed string            `json:"missed,omitempty"`
}

type Record struct {
	Start  []string            `json:"start,omitempty"`
	Steps  []Answer            `json:"steps"`
	Files  map[string]string   `json:"files,omitempty"`
	Remote map[string][]string `json:"remote,omitempty"`
	Clone  string              `json:"clone,omitempty"`
	Events []string            `json:"events,omitempty"`
}

func encode(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func (r *Record) Parts() map[string]string {
	out := map[string]string{}
	put := func(name, value string) {
		if value != "" {
			out[name] = value
		}
	}
	put("start", strings.Join(r.Start, "\n"))
	for i, a := range r.Steps {
		n := fmt.Sprint(i + 1)
		put(n+".status", fmt.Sprint(a.Status))
		for k, v := range a.Header {
			put(n+".header."+k, v)
		}
		if a.JSON != nil {
			put(n+".body", encode(a.JSON))
		} else {
			put(n+".body", a.Text)
		}
		put(n+".sent", strings.Join(a.Sent, "\n"))
		put(n+".missed", a.Missed)
	}
	for path, v := range r.Files {
		put("file "+path, v)
	}
	for branch, commits := range r.Remote {
		put("remote "+branch, strings.Join(commits, "\n--\n"))
	}
	put("clone", r.Clone)
	put("events", strings.Join(r.Events, "\n"))
	return out
}

type Change struct{ Was, Now string }

func Compare(was, now *Record) map[string]Change {
	a, b := was.Parts(), now.Parts()
	out := map[string]Change{}
	for k, v := range a {
		if b[k] != v {
			out[k] = Change{v, b[k]}
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			out[k] = Change{"", v}
		}
	}
	return out
}

func dataDir(root string) string { return filepath.Join(root, "internal", "agentcorpus", "testdata") }

func Render(records map[string]*Record) []byte {
	var b bytes.Buffer
	b.WriteString("{")
	for i, name := range sorted(records) {
		if i > 0 {
			b.WriteString(",")
		}
		var one bytes.Buffer
		e := json.NewEncoder(&one)
		e.SetEscapeHTML(false)
		e.SetIndent(" ", " ")
		if err := e.Encode(records[name]); err != nil {
			panic(err)
		}
		b.WriteString("\n " + encode(name) + ": " + strings.TrimRight(one.String(), "\n"))
	}
	b.WriteString("\n}\n")
	return b.Bytes()
}

func Path(root, area string) string { return filepath.Join(dataDir(root), area+".json") }

func Load(root string) (map[string]*Record, error) {
	out := map[string]*Record{}
	for _, area := range Areas() {
		b, err := os.ReadFile(Path(root, area))
		if err != nil {
			return nil, err
		}
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		var records map[string]*Record
		if err := d.Decode(&records); err != nil {
			return nil, fmt.Errorf("%s: %w", area, err)
		}
		for name, r := range records {
			out[area+"/"+name] = r
		}
	}
	return out, nil
}
