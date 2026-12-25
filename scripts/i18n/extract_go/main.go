package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

type message struct {
	Context  *string `json:"context"`
	Msgid    string  `json:"msgid"`
	Plural   *string `json:"plural"`
	Location string  `json:"location"`
}

type result struct {
	Messages []message `json:"messages"`
	Errors   []string  `json:"errors"`
}

var exceptions = map[string]string{
	"internal/agenterrors.Spec":  "the texts are read from the JSON files",
	"internal/agenterrors.Text":  "the texts are read from the JSON files",
	"internal/notify.StoredSpec": "a text saved earlier",
	"internal/routesapi.specOf":  "a text saved earlier",
}

var dataFiles = []string{"internal/agenterrors/messages.json", "internal/agenterrors/raw.json"}

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	root, err := filepath.Abs(root)
	if err == nil {
		var out result
		if out, err = extract(root, exceptions, dataFiles); err == nil {
			err = json.NewEncoder(os.Stdout).Encode(out)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func extract(root string, allowed map[string]string, data []string) (result, error) {
	p, err := load(root)
	if err != nil {
		return result{}, err
	}
	t := newTracer(p, allowed)
	t.run()
	for _, name := range data {
		if err := t.read(name); err != nil {
			return result{}, err
		}
	}
	if err := t.readPages(); err != nil {
		return result{}, err
	}
	out := result{Messages: []message{}, Errors: append([]string{}, p.problems...)}
	for text := range t.errors {
		out.Errors = append(out.Errors, text)
	}
	sort.Strings(out.Errors)
	out.Messages = append(out.Messages, t.messages...)
	sort.SliceStable(out.Messages, func(i, j int) bool {
		a, b := out.Messages[i], out.Messages[j]
		if a.Msgid != b.Msgid {
			return a.Msgid < b.Msgid
		}
		return a.Location < b.Location
	})
	return out, nil
}

func (t *tracer) read(name string) error {
	raw, err := os.ReadFile(filepath.Join(t.root, filepath.FromSlash(name)))
	if err != nil {
		return err
	}
	var table map[string]struct {
		ID     string            `json:"id"`
		Plural *string           `json:"plural"`
		Params map[string]string `json:"params"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	for code, entry := range table {
		m := message{Msgid: entry.ID, Plural: entry.Plural, Location: name + ":" + code}
		g := &given{names: map[string]bool{}}
		for key := range entry.Params {
			g.names[key] = true
		}
		if entry.ID == "" {
			t.errors[m.Location+": the text is empty"] = true
			continue
		}
		if why := placeholders(m, g); why != "" {
			t.errors[fmt.Sprintf("%s: %q %s", m.Location, m.Msgid, why)] = true
			continue
		}
		t.messages = append(t.messages, m)
	}
	return nil
}
