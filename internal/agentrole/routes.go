package agentrole

import (
	"net/http"
	"path"
	"strings"
)

type call struct {
	*http.Request
	Arg     string
	MainKey bool
}

type handler func(http.ResponseWriter, *call)

type route struct {
	method   string
	path     string
	serve    handler
	mainOnly bool
}

const argument = "{}"

func (a *App) table() []route {
	return []route{
		{method: "GET", path: "/api/events", serve: a.readEvents},

		{method: "GET", path: "/api/keys", serve: a.listKeys},
		{method: "POST", path: "/api/keys", serve: a.createKey, mainOnly: true},
		{method: "DELETE", path: "/api/keys/{}", serve: a.deleteKey, mainOnly: true},

		{method: "GET", path: "/api/configs", serve: a.configs.read},
		{method: "POST", path: "/api/configs", serve: a.configs.write},

		{method: "GET", path: "/api/static", serve: a.static.read},
		{method: "POST", path: "/api/static", serve: a.static.write},
		{method: "GET", path: "/api/traefik/plugins", serve: a.static.plugins},

		{method: "GET", path: "/api/backups", serve: a.backups.list},
		{method: "POST", path: "/api/backup/create", serve: a.backups.create},
		{method: "POST", path: "/api/restore/{}", serve: a.backups.restore},
		{method: "POST", path: "/api/backup/delete/{}", serve: a.backups.remove},

		{method: "GET", path: "/api/routes/{}/raw", serve: a.raw.read},
		{method: "POST", path: "/api/routes/{}/raw", serve: a.raw.save},

		{method: "GET", path: "/api/traefik/overview", serve: a.traefik.overview},
		{method: "GET", path: "/api/traefik/version", serve: a.traefik.version},
		{method: "GET", path: "/api/traefik/entrypoints", serve: a.traefik.entryPoints},
		{method: "GET", path: "/api/traefik/router/{}", serve: a.traefik.router},
		{method: "GET", path: "/api/traefik/routers", serve: a.traefik.routers},
		{method: "GET", path: "/api/traefik/services", serve: a.traefik.services},
		{method: "GET", path: "/api/traefik/middlewares", serve: a.traefik.middlewares},
		{method: "GET", path: "/api/traefik/logs", serve: a.logs.read},
		{method: "GET", path: "/api/logs/pq", serve: a.logs.postQuantum},

		{method: "GET", path: "/api/static/status", serve: a.restart.status},
		{method: "POST", path: "/api/static/restart", serve: a.restart.now},

		{method: "GET", path: "/api/traefik/certs", serve: a.certs.list},
		{method: "GET", path: "/api/traefik/certs/status", serve: a.certs.status},
		{method: "POST", path: "/api/traefik/certs/delete", serve: a.certs.remove},

		{method: "GET", path: "/api/crowdsec/decisions", serve: a.crowdsec.decisions},
		{method: "POST", path: "/api/crowdsec/decisions", serve: a.crowdsec.add},
		{method: "DELETE", path: "/api/crowdsec/decisions/{}", serve: a.crowdsec.remove},
		{method: "GET", path: "/api/crowdsec/decisions/search", serve: a.crowdsec.search},
		{method: "GET", path: "/api/crowdsec/alerts", serve: a.crowdsec.alerts},
		{method: "GET", path: "/api/crowdsec/summary", serve: a.crowdsec.summary},

		{method: "GET", path: "/api/backup/git/status", serve: a.git.status},
		{method: "POST", path: "/api/backup/git/push", serve: a.git.push},
		{method: "POST", path: "/api/backup/git/test", serve: a.git.test},
		{method: "GET", path: "/api/backup/git/commits", serve: a.git.commits},
		{method: "GET", path: "/api/backup/git/commit/{}/diff", serve: a.git.diff},
		{method: "POST", path: "/api/backup/git/restore/{}", serve: a.git.restore},
		{method: "DELETE", path: "/api/backup/git/repo", serve: a.git.reset},
	}
}

func (r *route) match(method, target string) (string, bool) {
	if r.method != method {
		return "", false
	}
	before, after, open := strings.Cut(r.path, argument)
	if !open {
		return "", r.path == target
	}
	if len(target) < len(before)+len(after) || !strings.HasPrefix(target, before) || !strings.HasSuffix(target, after) {
		return "", false
	}
	return target[len(before) : len(target)-len(after)], true
}

func tidy(escaped string) bool {
	clean := path.Clean(escaped)
	if strings.HasSuffix(escaped, "/") && clean != "/" {
		clean += "/"
	}
	return clean == escaped
}

func (a *App) dispatch(w http.ResponseWriter, c *call) {
	if tidy(c.URL.EscapedPath()) {
		for i := range a.routes {
			r := &a.routes[i]
			arg, ok := r.match(c.Method, c.URL.Path)
			if !ok {
				continue
			}
			if r.mainOnly && !c.MainKey {
				fail(w, http.StatusForbidden, "main_key_required", nil, mainKeyText)
				return
			}
			c.Arg = arg
			r.serve(w, c)
			return
		}
	}
	notFound(w)
}

func notFound(w http.ResponseWriter) {
	fail(w, http.StatusNotFound, "not_found", nil, "not found")
}
