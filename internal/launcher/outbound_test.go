package launcher

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestRequestsAreOnlyBuiltWhereTheyNameTheProgram(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", `{{if not .Standard}}{{$d := .Dir}}{{range .GoFiles}}{{$d}}/{{.}}{{"\n"}}{{end}}{{end}}`, "../../cmd/traefik-manager").Output()
	if err != nil {
		t.Fatal(err)
	}
	builds := regexp.MustCompile(`http\.NewRequest(?:WithContext)?\(|http\.(?:Get|Post|Head|PostForm)\("|http\.DefaultClient`)
	var found []string
	for _, f := range strings.Fields(string(out)) {
		name := filepath.Base(filepath.Dir(f)) + "/" + filepath.Base(f)
		if !strings.Contains(f, "/internal/") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"net/http"`) || !builds.Match(b) {
			continue
		}
		found = append(found, name)
		if !strings.Contains(string(b), `"User-Agent"`) {
			t.Errorf("%s builds a request and sets no User-Agent", name)
		}
	}
	slices.Sort(found)
	if want := []string{"command/health.go", "dockerhost/conn.go", "notify/providers.go", "reach/reach.go", "reach/send.go", "routesapi/pqway.go"}; !slices.Equal(found, want) {
		t.Errorf("requests are built in %v, want %v: a new place has to name the program", found, want)
	}
}
