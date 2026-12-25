package routes

import (
	"compress/gzip"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var update = flag.Bool("update", false, "rewrite testdata/undecided.txt and testdata/differs.txt")

type vector struct {
	Name     string          `json:"name"`
	Files    [][2]string     `json:"files"`
	Multi    bool            `json:"multi"`
	Dir      bool            `json:"dir"`
	Ledger   json.RawMessage `json:"ledger"`
	Disabled json.RawMessage `json:"disabled"`
	Live     json.RawMessage `json:"live"`
	Services json.RawMessage `json:"services"`
	EPMW     json.RawMessage `json:"epmw"`
	External bool            `json:"external"`
	Internal bool            `json:"internal"`
	Out      *string         `json:"out"`
	Error    string          `json:"error"`
}

func loadVectors(t *testing.T) []vector {
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Builds []vector       `json:"builds"`
		Static []staticVector `json:"static"`
	}
	if err := json.NewDecoder(gz).Decode(&out); err != nil {
		t.Fatal(err)
	}
	staticVectors = out.Static
	return out.Builds
}

type staticVector struct {
	Name string `json:"name"`
	Text string `json:"text"`
	Out  string `json:"out"`
}

var staticVectors []staticVector

func TestStaticEntryPointsMatchV1(t *testing.T) {
	loadVectors(t)
	if len(staticVectors) == 0 {
		t.Fatal("no static vectors")
	}
	for _, v := range staticVectors {
		got, err := EntryPointMiddlewares(write(t, "traefik.yml", []byte(v.Text)))
		if err != nil {
			t.Errorf("%s: %v", v.Name, err)
			continue
		}
		b, err := auth.PyJSON(Plain(got))
		if err != nil {
			t.Fatal(err)
		}
		var want any
		if err := json.Unmarshal([]byte(v.Out), &want); err != nil {
			t.Fatal(err)
		}
		w, _ := auth.PyJSON(want)
		if string(b) != string(w) {
			t.Errorf("%s: got %s want %s", v.Name, b, w)
		}
	}
}

func jsonDict(t *testing.T, raw json.RawMessage) any {
	v, err := yamlrt.DecodeJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	out, err := FromJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func englishErrors(files []*Parsed) []any {
	out := []any{}
	for _, p := range files {
		if !p.Exists {
			continue
		}
		name := basename(p.Path)
		if p.ReadError {
			out = append(out, map[string]any{"file": name, "error": "Could not read this file"})
		} else if p.Error != nil {
			out = append(out, map[string]any{"file": name, "error": *p.Error})
		}
		for _, s := range p.Dropped {
			text := s + " is not a map, so it is not shown"
			if s == "" {
				text = "The file is not a map of sections, so nothing in it is shown"
			}
			out = append(out, map[string]any{"file": name, "error": text})
		}
	}
	return out
}

func runVector(t *testing.T, v vector) (string, string, error) {
	dir := t.TempDir()
	var files []*Parsed
	for _, f := range v.Files {
		p := filepath.Join(dir, f[0])
		if err := os.WriteFile(p, []byte(f[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		parsed, err := ReadFile(p)
		if err != nil {
			return "", "read", err
		}
		files = append(files, parsed)
	}
	ledger, _ := jsonDict(t, v.Ledger).(*Dict)
	disabled, _ := jsonDict(t, v.Disabled).(*Dict)
	epmw, _ := jsonDict(t, v.EPMW).(*Dict)
	live, _ := jsonDict(t, v.Live).(*Dict)
	services, _ := jsonDict(t, v.Services).(*Dict)
	if ledger == nil {
		ledger = NewDict()
	}
	fetch := func(path string) (any, error) {
		parts := strings.Split(path, "/")
		src := live
		if parts[3] == "services" {
			src = services
		}
		if src == nil {
			return nil, nil
		}
		return src.GetOr(parts[2], nil), nil
	}
	in := &Input{Files: files, Multi: v.Multi, DirSet: v.Dir, DisabledRoutes: disabled, Ledger: ledger,
		EntryPointMW: func() *Dict { return epmw }, Fetch: fetch, IncludeExternal: v.External, IncludeInternal: v.Internal,
		LiveTLS: !v.External}
	out, why, err := Build(in)
	if err != nil {
		return "", why, err
	}
	b, err := auth.PyJSON(map[string]any{"apps": Plain(out.Apps), "middlewares": Plain(out.Middlewares), "configErrors": englishErrors(files)})
	if err != nil {
		return "", "encode", ErrUndecided
	}
	return string(b), "", nil
}

func checkList(t *testing.T, name string, lines []string) {
	t.Helper()
	sort.Strings(lines)
	path := filepath.Join("testdata", name)
	text := strings.Join(lines, "\n") + "\n"
	if *update {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	} else if want, err := os.ReadFile(path); err != nil || string(want) != text {
		t.Errorf("%s changed (%d lines now): run go test ./internal/routes -run TestVectorsMatchV1 -update and review", name, len(lines))
	}
}

func TestVectorsMatchV1(t *testing.T) {
	var undecided, differs []string
	equal := 0
	for _, v := range loadVectors(t) {
		got, why, err := runVector(t, v)
		switch {
		case err != nil && v.Out != nil:
			t.Errorf("%s: v1 answers, Go does not: %s", v.Name, why)
		case err != nil:
			undecided = append(undecided, v.Name)
		case v.Out == nil:
			differs = append(differs, "v1 answers 500 ("+v.Error+")\t"+v.Name)
		case got == *v.Out:
			equal++
		default:
			reason := viewtest.WhyListDiffers(got, *v.Out)
			if reason == "" {
				i := 0
				for i < len(got) && i < len(*v.Out) && got[i] == (*v.Out)[i] {
					i++
				}
				lo := max(0, i-80)
				t.Errorf("%s: differs at %d\n got ...%s\nwant ...%s", v.Name, i, got[lo:min(len(got), i+80)], (*v.Out)[lo:min(len(*v.Out), i+80)])
			}
			differs = append(differs, reason+"\t"+v.Name)
		}
	}
	checkList(t, "undecided.txt", undecided)
	checkList(t, "differs.txt", differs)
	t.Logf("%d equal, %d different with a reason, %d left to v1", equal, len(differs), len(undecided))
}
