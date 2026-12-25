package agentrole

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestRequestsAreOnlyBuiltWhereTheyNameTheAgent(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", `{{if not .Standard}}{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}`, "../../cmd/tma").Output()
	if err != nil {
		t.Fatal(err)
	}
	builds := regexp.MustCompile(`http\.NewRequest(?:WithContext)?\(|http\.(?:Get|Post|Head|PostForm)\("|http\.DefaultClient`)
	var found []string
	for _, f := range strings.Fields(string(out)) {
		if !strings.Contains(f, "/internal/") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"net/http"`) {
			continue
		}
		for range builds.FindAll(b, -1) {
			found = append(found, filepath.Base(filepath.Dir(f))+"/"+filepath.Base(f))
		}
	}
	slices.Sort(found)
	if want := []string{"agentrole/traefik.go", "dockerhost/conn.go", "reach/reach.go", "reach/reach.go", "reach/send.go"}; !slices.Equal(found, want) {
		t.Errorf("requests are built in %v, want %v: a new place has to send the user agent of the agent", found, want)
	}
}
