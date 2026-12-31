package agentrole

import (
	"net/http"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

func (a *App) curvesAllowed(w http.ResponseWriter, c *call, names []string) (warning string, ok bool) {
	if len(names) == 0 {
		return "", true
	}
	v := routes.JudgeCurves(a.traefik.running(c.Context()), names)
	switch {
	case v == nil:
		return "", true
	case v.Refused:
		fail(w, http.StatusBadRequest, v.Code, v.Params, v.Text(i18n.Null))
		return "", false
	}
	return v.Text(i18n.Null), true
}
