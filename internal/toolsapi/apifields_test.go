package toolsapi

import (
	"path/filepath"
	"regexp"
	"testing"
)

func TestTheServedAPIDescriptionNamesTheOriginalProtocol(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	b := newBench(t, &API{AppDir: root}, nil)
	code, _, w := b.do("GET", "/openapi.yaml", nil)
	for _, field := range []string{"originalProtocol", "originalConfigFile"} {
		if code != 200 || !regexp.MustCompile(`(?m)^ +`+field+`:`).MatchString(w.Body.String()) {
			t.Fatalf("%d, %d bytes without %s: the mobile apps look for that line", code, w.Body.Len(), field)
		}
	}
}
