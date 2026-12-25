package configpaths

import (
	"path/filepath"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

func (l List) Absolute() bool {
	for _, p := range l.Paths {
		if !strings.HasPrefix(p, "/") {
			return false
		}
	}
	return true
}

func (l List) Keys() map[string]string {
	counts := map[string]int{}
	for _, p := range l.Paths {
		counts[Basename(p)]++
	}
	root := ""
	if l.DirSet && l.Dir != "" {
		root = pypath.Realpath(l.Dir)
	} else if len(l.Paths) > 0 {
		root = commonDir(l.Paths)
	}
	keys := make(map[string]string, len(l.Paths))
	for _, p := range l.Paths {
		base := Basename(p)
		keys[p] = base
		if root == "" || counts[base] <= 1 {
			continue
		}
		if rel, err := filepath.Rel(root, pypath.Realpath(p)); err == nil && !strings.HasPrefix(rel, "..") {
			keys[p] = rel
		}
	}
	return keys
}

func commonDir(paths []string) string {
	var common []string
	for i, p := range paths {
		segs := strings.Split(strings.Trim(filepath.Dir(pypath.Realpath(p)), "/"), "/")
		if i == 0 {
			common = segs
			continue
		}
		n := 0
		for n < len(common) && n < len(segs) && common[n] == segs[n] {
			n++
		}
		common = common[:n]
	}
	return "/" + strings.Join(common, "/")
}

func Stem(key string) string { return strings.ReplaceAll(key, "/", "__") }
