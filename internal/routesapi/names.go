package routesapi

import (
	"slices"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

func Unusable(c *gate.Call, files []*routes.Parsed) (gate.Reply, bool) {
	for _, p := range files {
		if p.ReadError || p.Error != nil {
			return unusable(c, p)
		}
	}
	return gate.Reply{}, false
}

func unusable(c *gate.Call, p *routes.Parsed) (gate.Reply, bool) {
	why := errorText(c, p)
	text := i18n.Render(&i18n.Spec{ID: "%(file)s could not be parsed, so nothing was saved. Fix the file first: %(error)s",
		Params: []i18n.Param{{Key: "file", Value: configpaths.Basename(p.Path)}, {Key: "error", Value: why}}}, c.T())
	return jsonReply(409, map[string]any{"ok": false, "error": text, "message": text})
}

func namesOf(files []*routes.Parsed) (gate.Reply, bool) {
	out := []any{}
	for _, n := range routes.RouterNames(files) {
		out = append(out, n)
	}
	return jsonReply(200, out)
}

func (a *API) routerNames(c *gate.Call) (gate.Reply, bool) {
	list, ok := configpaths.Current(a.paths())
	if !ok {
		return gate.Reply{}, false
	}
	release, ok := acquireListSlot(c.Request().Context())
	if !ok {
		return gate.Reply{}, false
	}
	defer release()
	files, ok := readConfigs(c.Request().Context(), list.Paths[:1], routes.ReadFileContext)
	if !ok {
		return gate.Reply{}, false
	}
	if files[0].Unusable() {
		return unusable(c, files[0])
	}
	return namesOf(files)
}

func (a *API) routerNamesAny(c *gate.Call) (gate.Reply, bool) {
	server := settings.PyStrip(queryArg(c, "server"))
	if server == "" {
		return a.routerNames(c)
	}
	ag, ok := a.agentByID(c, server)
	if !ok {
		return gate.Reply{}, false
	}
	if ag == nil {
		return jsonReply(404, map[string]any{"error": c.T().Gettext("Unknown server")})
	}
	ctx, budget := c.Request().Context(), routes.NewBudget()
	listing, ok := a.listAgent(c, ag, budget)
	if !ok {
		return gate.Reply{}, false
	}
	release, ok := acquireListSlot(ctx)
	if !ok {
		return gate.Reply{}, false
	}
	defer release()
	files := make([]*routes.Parsed, 0, len(listing.Files))
	for _, f := range listing.Files {
		p, err := routes.ParseAgentText(ctx, budget, f[0], f[1])
		if err != nil {
			return gate.Reply{}, false
		}
		if i := slices.IndexFunc(files, func(f *routes.Parsed) bool { return f.Path == p.Path }); i >= 0 {
			files[i] = p
			continue
		}
		files = append(files, p)
	}
	usable := slices.DeleteFunc(slices.Clone(files), (*routes.Parsed).Unusable)
	if len(usable) == 0 && len(files) > 0 {
		return unusable(c, files[0])
	}
	return namesOf(usable)
}
