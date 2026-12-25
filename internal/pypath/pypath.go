package pypath

import (
	"os"
	"strings"
)

func Realpath(filename string) string {
	type item struct {
		name   string
		marker bool
		link   string
	}
	parts := strings.Split(filename, "/")
	rest := make([]item, 0, len(parts))
	for i := len(parts) - 1; i >= 0; i-- {
		rest = append(rest, item{name: parts[i]})
	}
	partCount := len(parts)
	path := "/"
	if !strings.HasPrefix(filename, "/") {
		wd, err := os.Getwd()
		if err == nil {
			path = wd
		}
	}
	seen := map[string]*string{}
	for partCount > 0 {
		it := rest[len(rest)-1]
		rest = rest[:len(rest)-1]
		if it.marker {
			p := path
			seen[it.link] = &p
			continue
		}
		partCount--
		name := it.name
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			if i := strings.LastIndex(path, "/"); i > 0 {
				path = path[:i]
			} else {
				path = "/"
			}
			continue
		}
		newpath := path + "/" + name
		if path == "/" {
			newpath = "/" + name
		}
		st, err := os.Lstat(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if st.Mode()&os.ModeSymlink == 0 {
			path = newpath
			continue
		}
		if cached, ok := seen[newpath]; ok {
			if cached != nil {
				path = *cached
				continue
			}
			path = newpath
			continue
		}
		target, err := os.Readlink(newpath)
		if err != nil {
			path = newpath
			continue
		}
		if strings.HasPrefix(target, "/") {
			path = "/"
		}
		seen[newpath] = nil
		rest = append(rest, item{marker: true, link: newpath})
		tparts := strings.Split(target, "/")
		for i := len(tparts) - 1; i >= 0; i-- {
			rest = append(rest, item{name: tparts[i]})
		}
		partCount += len(tparts)
	}
	return path
}
