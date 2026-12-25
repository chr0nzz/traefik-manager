package settings

import (
	"fmt"
	"regexp"
	"strings"
)

var quotedName = regexp.MustCompile(`^["']*([A-Za-z0-9_.-]{0,64})`)

func (s *Store) QuotedNames() []string {
	blob, missing, err := ReadFile(s.Path)
	if err != nil || missing {
		return nil
	}
	data, err := Document(blob)
	if err != nil {
		return nil
	}
	var out []string
	var lines []string
	for _, it := range data {
		if !strings.ContainsAny(it.Key, `"'`) {
			continue
		}
		if lines == nil {
			lines = splitSource(string(blob)).lines
		}
		out = append(out, fmt.Sprintf("line %d %s", lineOf(lines, it.Key), quotedName.FindStringSubmatch(it.Key)[1]))
	}
	return out
}

func lineOf(lines []string, name string) int {
	found := 0
	for i, line := range lines {
		if strings.HasPrefix(line, name) {
			return i + 1
		}
		if found == 0 && !strings.HasPrefix(line, "#") && strings.Contains(line, name) {
			found = i + 1
		}
	}
	return found
}
