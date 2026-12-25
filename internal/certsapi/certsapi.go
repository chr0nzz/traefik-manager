package certsapi

import (
	"log"
	"strings"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/acmestore"
	"github.com/chr0nzz/traefik-manager/internal/auth"
	"github.com/chr0nzz/traefik-manager/internal/certusage"
	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const maxExcluded = 500

type API struct {
	Settings *settings.Store
	Paths    *settings.Paths
	Routes   *routesapi.API
	Control  *traefikctl.Control
	Limits   *traefikctl.Limits
	Notify   *notify.Store
	Now      func() time.Time

	AgentUsage func(c *gate.Call, server string) (*certusage.Input, *gate.Reply, bool)
}

func (a *API) Handlers() map[string]gate.Handler {
	return map[string]gate.Handler{
		"api_certs":        view(a.list),
		"api_certs_manage": view(a.manage),
		"api_certs_usage":  view(a.usage),
		"api_certs_delete": remover{a},
	}
}

type view func(c *gate.Call) (gate.Reply, bool)

func (v view) Prepare(c *gate.Call) bool         { return true }
func (v view) Limits(c *gate.Call) []*gate.Limit { return nil }
func (v view) Serve(c *gate.Call) gate.Reply     { return c.State.(gate.Reply) }
func (v view) Decide(c *gate.Call) bool {
	r, ok := v(c)
	c.State = r
	return ok
}

func reply(status int, v any) (gate.Reply, bool) {
	b, err := auth.PyJSON(v)
	if err != nil {
		return gate.Reply{}, false
	}
	return gate.Reply{Status: status, Ctype: "application/json", Body: append(b, '\n')}, true
}

func failure(c *gate.Call, status int, spec *i18n.Spec) gate.Reply {
	return gate.JSONReply(status, map[string]any{"error": i18n.Render(spec, c.T())})
}

func (a *API) settings() (yamlrt.Map, bool) {
	s, unreadable := a.Settings.LoadState()
	return s, s != nil && unreadable == ""
}

func serverArg(c *gate.Call) string {
	v, _ := c.Query("server")
	return settings.PyStrip(v)
}

type stores struct {
	files   []string
	refused *i18n.Spec
	static  string
	reader  *settings.Reader
}

func (a *API) stores(warn *log.Logger, configs []string) (*stores, bool) {
	s, ok := a.settings()
	if !ok {
		return nil, false
	}
	acme, refused, ok := a.Paths.Configured("acme", s, warn)
	if !ok {
		return nil, false
	}
	static, _, ok := a.Paths.Configured("static", s, nil)
	if !ok {
		return nil, false
	}
	return &stores{files: acmestore.Files(acme, warn), refused: refused, static: static, reader: a.Paths.Reader(configs, acme, static)}, true
}

func (s *stores) resolve(warn *log.Logger) func(string) string {
	return func(p string) string { return s.reader.Resolve(p, warn) }
}

func fileCerts(files *routesapi.Files, abs func(string) string) []any {
	var out []any
	for _, p := range files.Parsed {
		tls, _ := p.Display.Get("tls")
		block, _ := tls.(*routes.Dict)
		certs, _ := block.GetOr("certificates", nil).([]any)
		for _, item := range certs {
			entry, _ := item.(*routes.Dict)
			path, _ := entry.GetOr("certFile", "").(string)
			if path == "" {
				continue
			}
			if strings.Contains(path, "{{") {
				continue
			}
			cert, ok := acmestore.FileCert(abs(path))
			if !ok {
				cert = map[string]any{"resolver": "file", "main": configpaths.Basename(path), "sans": []any{}, "not_after": nil, "certFile": path}
			}
			if cert != nil {
				cert["certFile"] = path
				out = append(out, cert)
			}
		}
	}
	return out
}

func (a *API) certs(c *gate.Call, files *routesapi.Files) ([]any, *acmestore.Listing, *stores, bool) {
	s, ok := a.stores(c.Warn(), files.Paths)
	if !ok {
		return nil, nil, nil, false
	}
	listing := acmestore.List(s.files, s.resolve(c.Warn()), c.Error())
	certs := make([]any, 0, len(listing.Certs))
	for _, cert := range listing.Certs {
		certs = append(certs, cert)
	}
	return append(certs, fileCerts(files, a.Paths.Env().Abs)...), listing, s, true
}

func (a *API) list(c *gate.Call) (gate.Reply, bool) {
	files, release, ok := a.Routes.ConfigFiles(c)
	if !ok {
		return gate.Reply{}, false
	}
	defer release()
	certs, listing, _, ok := a.certs(c, files)
	if !ok {
		return gate.Reply{}, false
	}
	problems := listing.Errors
	if !listing.Found {
		problems = append(problems, "Set ACME_JSON_PATH env var or configure the path in Settings. "+
			"Several files can be given comma-separated, or point it at a directory.")
	}
	body := map[string]any{"certs": certs}
	if len(certs) == 0 && len(problems) > 0 {
		body["error"] = strings.Join(problems, " | ")
	}
	if broken := files.ErrorsOf(c, "tls"); len(broken) > 0 {
		body["configErrors"] = broken
	}
	return reply(200, body)
}

func (a *API) usage(c *gate.Call) (gate.Reply, bool) {
	var exclude []string
	for _, id := range c.Args()["exclude"] {
		if id = settings.PyStrip(id); id != "" && len(exclude) < maxExcluded {
			exclude = append(exclude, id)
		}
	}
	read := a.hostUsage
	if server := serverArg(c); server != "" {
		read = func(c *gate.Call) (*certusage.Input, *gate.Reply, bool) { return a.AgentUsage(c, server) }
	}
	in, no, ok := read(c)
	if !ok {
		return gate.Reply{}, false
	}
	if no != nil {
		return *no, true
	}
	in.Exclude, in.Now, in.T = exclude, a.now(), c.T()
	return reply(200, in.Analyze())
}

func (a *API) hostUsage(c *gate.Call) (*certusage.Input, *gate.Reply, bool) {
	files, release, ok := a.Routes.ConfigFiles(c)
	if !ok {
		return nil, nil, false
	}
	defer release()
	certs, _, s, ok := a.certs(c, files)
	if !ok {
		return nil, nil, false
	}
	resolvers, known := routes.CertResolvers(s.static)
	apps, complete, ok := a.Routes.AllApps(c, files)
	if !ok {
		return nil, nil, false
	}
	configs := make([]any, 0, len(files.Parsed))
	for _, p := range files.Parsed {
		configs = append(configs, p.Display)
	}
	return &certusage.Input{Certs: certs, Apps: apps, Configs: configs, Resolvers: resolvers, Known: known, RoutersOK: complete,
		ConfigsOK: files.Readable()}, nil, true
}

func (a *API) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}
