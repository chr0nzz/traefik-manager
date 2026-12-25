package routesapi

import (
	"os"

	"github.com/chr0nzz/traefik-manager/internal/ownfile/v1form"
)

func readSettings(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	return []byte(v1form.YAML(string(b))), err
}
