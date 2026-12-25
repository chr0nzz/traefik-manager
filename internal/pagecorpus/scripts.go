package pagecorpus

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type Scripts struct {
	t     *testing.T
	in    io.WriteCloser
	out   *bufio.Reader
	known map[[3]string][]string
	all   bool
}

type reply struct {
	Problem string      `json:"problem"`
	JSON    [][2]string `json:"json"`
}

func NewScripts(t *testing.T) *Scripts {
	t.Helper()
	node := os.Getenv("TM_NODE")
	missing := t.Skipf
	if node != "" {
		missing = t.Fatalf
	} else {
		node = "node"
	}
	if _, err := os.Stat(filepath.Join("..", "..", "scripts", "i18n", "node_modules", "acorn")); err != nil {
		missing("the page compare needs acorn: run make i18n-tools")
	}
	bin, err := exec.LookPath(node)
	if err != nil {
		missing("the page compare needs Node: %v", err)
	}
	cmd := exec.Command(bin, filepath.Join("..", "pagecorpus", "same_script.mjs"))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return &Scripts{t: t, in: in, out: bufio.NewReaderSize(out, 1<<20), known: map[[3]string][]string{}}
}

func (s *Scripts) same(kind, v1, other string) []string {
	if v1 == other && !s.all {
		return nil
	}
	return s.once(kind, v1, other, func() []string { return s.ask(kind, v1, other) })
}

func (s *Scripts) once(kind, v1, other string, compare func() []string) []string {
	key := [3]string{kind, v1, other}
	d, ok := s.known[key]
	if !ok {
		d = compare()
		s.known[key] = d
	}
	return d
}

func (s *Scripts) ask(kind, v1, other string) []string {
	b, err := json.Marshal([]string{kind, v1, other})
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.in.Write(append(b, '\n')); err != nil {
		s.t.Fatalf("the script compare stopped: %v", err)
	}
	line, err := s.out.ReadBytes('\n')
	if err != nil {
		s.t.Fatalf("the script compare stopped: %v", err)
	}
	var r reply
	if err := json.Unmarshal(line, &r); err != nil {
		s.t.Fatal(err)
	}
	var out []string
	if r.Problem != "" {
		out = append(out, r.Problem)
	}
	for _, pair := range r.JSON {
		if d := sameJSON(pair[0], pair[1]); d != "" {
			out = append(out, "JSON.parse: "+d)
		}
	}
	return out
}
