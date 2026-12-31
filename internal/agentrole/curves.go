package agentrole

import (
	"net/http"
	"sync"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func (a *App) versionFor(c *call, content string) func() string {
	version := sync.OnceValue(func() string { return a.traefik.running(c.Context()) })
	if len(routes.NewCurves("", content)) > 0 {
		version()
	}
	return version
}

func (a *App) curvesAllowed(w http.ResponseWriter, version func() string, names []string) (warning string, ok bool) {
	if len(names) == 0 {
		return "", true
	}
	v := routes.JudgeCurves(version(), names)
	switch {
	case v == nil:
		return "", true
	case v.Refused:
		fail(w, http.StatusBadRequest, v.Code, v.Params, v.Text(i18n.Null))
		return "", false
	}
	return v.Text(i18n.Null), true
}
