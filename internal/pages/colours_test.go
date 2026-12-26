package pages

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	fixedBlue   = regexp.MustCompile(`rgba\(\s*36\s*,\s*161\s*,\s*222|var\(--blue\)|#24a1de`)
	meansBlue   = regexp.MustCompile(`badge-http|ph-arrows-split|set_it_up|ph-info text-sm|rm-node-http|rm-proto-http|d-proto-http|notif-icon\.info|rm-lg-req|rm-pkt|58a6ff|--(blue|accent|accent-tint|side-active-bg|tm-accent):`)
	ownColours  = map[string]bool{"api.html": true, "routemap.js": true, "look.js": true, "customize.js": true}
	colourFiles = map[string]bool{".css": true, ".js": true, ".html": true}
)

func TestTheAccentIsNeverAFixedBlue(t *testing.T) {
	seen := 0
	for _, root := range []string{"../../static", "templates"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "vendor" {
				return fs.SkipDir
			}
			if d.IsDir() || !colourFiles[filepath.Ext(path)] || ownColours[d.Name()] {
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			seen++
			for i, line := range strings.Split(string(b), "\n") {
				if fixedBlue.MatchString(line) && !meansBlue.MatchString(line) {
					t.Errorf("%s:%d uses a fixed blue, var(--accent) follows the theme: %.120s", path, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if seen < 40 {
		t.Errorf("only %d files were read", seen)
	}
}
