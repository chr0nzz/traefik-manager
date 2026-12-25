package pages

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/gate"
)

type icon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose,omitempty"`
}

type appManifest struct {
	Name            string `json:"name"`
	ShortName       string `json:"short_name"`
	Description     string `json:"description"`
	Icons           []icon `json:"icons"`
	StartURL        string `json:"start_url"`
	Display         string `json:"display"`
	Orientation     string `json:"orientation"`
	BackgroundColor string `json:"background_color"`
	ThemeColor      string `json:"theme_color"`
	Scope           string `json:"scope"`
}

func manifestFor(basePath string) ([]byte, error) {
	m := appManifest{
		Name:            "Traefik Manager",
		ShortName:       "Traefik",
		Description:     "Manage your Traefik reverse proxy routes, services and middlewares",
		StartURL:        basePath + "/",
		Display:         "standalone",
		Orientation:     "portrait-primary",
		BackgroundColor: "#0d1117",
		ThemeColor:      "#0d1117",
		Scope:           basePath + "/",
	}
	for _, size := range []int{48, 72, 96, 128, 144, 152, 192, 256, 384, 512} {
		i := icon{Src: fmt.Sprintf("%s/static/icons/icon-%dx%d.png", basePath, size, size), Sizes: fmt.Sprintf("%dx%d", size, size), Type: "image/png"}
		if size == 192 || size == 512 {
			i.Purpose = "any maskable"
		}
		m.Icons = append(m.Icons, i)
	}
	return json.Marshal(m)
}

type manifest struct{ a *API }

func (manifest) Prepare(*gate.Call) bool         { return true }
func (manifest) Limits(*gate.Call) []*gate.Limit { return nil }

func (m manifest) Serve(c *gate.Call) gate.Reply {
	c.CSRFToken(m.a.Random.TokenHex)
	body, err := manifestFor(c.BasePath())
	if err != nil {
		return gate.HTMLError(http.StatusInternalServerError, "Internal Server Error", gate.InternalError)
	}
	return gate.Reply{Status: http.StatusOK, Ctype: "application/manifest+json", Body: body}
}
