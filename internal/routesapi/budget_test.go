package routesapi

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func TestListReadsShareOneRequestBudget(t *testing.T) {
	dir := t.TempDir()
	src := "a: &a '{{ " + strings.Repeat("v", 100<<10) + " }}'\nx: [" + strings.TrimSuffix(strings.Repeat("*a, ", 300), ", ") + "]\n"
	paths := make([]string, 60)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("f%02d.yml", i))
		os.WriteFile(paths[i], []byte(src), 0o600)
	}
	if _, ok := readConfigs(context.Background(), paths[:1], routes.ReadFileContext); !ok {
		t.Fatal("one file refused on its own")
	}
	files, ok := readConfigs(context.Background(), paths, routes.ReadFileContext)
	named := 0
	for _, f := range files {
		if f.Error != nil && *f.Error == routes.TooLarge {
			named++
		}
	}
	if !ok || len(files) != 60 || named == 0 {
		t.Fatalf("60 aliased files read in one request, %d named as too large", named)
	}
}
