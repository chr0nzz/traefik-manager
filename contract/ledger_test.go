package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	ledgerTest = regexp.MustCompile("`(Test[A-Z][A-Za-z0-9_]*)(\\*?)`")
	goTest     = regexp.MustCompile(`(?m)^func (Test[A-Z][A-Za-z0-9_]*)\(`)
	ledgerFile = regexp.MustCompile("^\\| `(test_[a-z0-9_]+\\.py)` \\| (Go|Go, part stays|Stays|Obsolete: .+) \\| (.+) \\|$")
)

func TestTheLedgerIsClosed(t *testing.T) {
	raw, err := os.ReadFile("test-ledger.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	body, ends, ok := strings.Cut(text, "\n## The end of every file\n")
	if !ok {
		t.Fatal("the last table is missing")
	}
	rows := map[string]string{}
	for _, line := range strings.Split(ends, "\n") {
		if !strings.HasPrefix(line, "| `test_") {
			continue
		}
		m := ledgerFile.FindStringSubmatch(line)
		if m == nil {
			t.Errorf("no end: %.120s", line)
			continue
		}
		if rows[m[1]] != "" {
			t.Errorf("%s has two ends", m[1])
		}
		rows[m[1]] = m[2]
	}
	files, _ := filepath.Glob(filepath.Join("..", "tests", "test_*.py"))
	for _, f := range files {
		name := filepath.Base(f)
		if rows[name] == "" {
			t.Errorf("%s has no end", name)
		}
		if rows[name] == "Go" || strings.HasPrefix(rows[name], "Obsolete") {
			t.Errorf("%s has ended and is still there", name)
		}
		if strings.HasPrefix(rows[name], "Go") && !strings.Contains(body, "`"+name+"`") {
			t.Errorf("%s ends in Go tests, but none are named", name)
		}
	}
	for name, end := range rows {
		if _, err := os.Stat(filepath.Join("..", "tests", name)); err != nil && (end == "Stays" || end == "Go, part stays") {
			t.Errorf("%s stays and is not there", name)
		}
	}
	if len(rows) < 300 {
		t.Errorf("%d rows", len(rows))
	}

	known := map[string]bool{}
	filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && (d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") && path != "..") {
			return filepath.SkipDir
		}
		if err == nil && strings.HasSuffix(path, "_test.go") {
			b, _ := os.ReadFile(path)
			for _, m := range goTest.FindAllSubmatch(b, -1) {
				known[string(m[1])] = true
			}
		}
		return nil
	})
	named := 0
	for _, line := range strings.Split(body, "\n") {
		if cells := strings.SplitN(line, " | ", 2); len(cells) == 2 && strings.Contains(cells[0], "_test.go`") {
			line = cells[1]
		}
		for _, m := range ledgerTest.FindAllStringSubmatch(line, -1) {
			named++
			found := known[m[1]]
			for name := range known {
				found = found || m[2] == "*" && strings.HasPrefix(name, m[1])
			}
			if !found {
				t.Errorf("there is no Go test %s%s", m[1], m[2])
			}
		}
	}
	if named < 400 {
		t.Errorf("%d Go tests are named", named)
	}
}
