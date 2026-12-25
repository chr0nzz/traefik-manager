package setup

import (
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/providers"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const defaultService = "http://traefik-manager:5000"

type detected struct {
	domain, service, entryPoint string
	tabs                        []string
}

func (a *API) detect(c *gate.Call, s yamlrt.Map) detected {
	d := detected{}
	saved, _ := get(s, "self_route").(yamlrt.Map)
	d.domain, d.service = a.ownRoute(c, saved)
	if d.entryPoint = text(saved, "entry_point"); d.entryPoint == "" {
		d.entryPoint = a.Routes.BestEntrypoint(c)
	}
	client := &traefikapi.Client{Settings: a.Settings, Reach: a.Reach, Getenv: c.Getenv, Warn: c.Warn(), Error: c.Error()}
	if overview := client.Get(c.Request().Context(), "/api/overview"); !overview.None {
		d.tabs = providers.TabsFromOverview(overview.Value)
	}
	if d.tabs == nil {
		d.tabs = []string{}
	}
	return d
}

func (a *API) ownRoute(c *gate.Call, saved yamlrt.Map) (domain, service string) {
	if domain := text(saved, "domain"); domain != "" {
		return domain, text(saved, "service_url")
	}
	if domain := a.Routes.OwnDomain(c); domain != "" {
		return domain, defaultService
	}
	labels, err := a.Docker.OwnLabels(c.Request().Context())
	if traefikctl.Refused(err) {
		c.Info().Print("The Docker API refused to list containers, so the Traefik Manager route is not detected from labels")
	}
	return routes.OwnRouteFromLabels(labels)
}

func (a *API) wizardPage(c *gate.Call, s yamlrt.Map, message string) gate.Reply {
	d := a.detect(c, s)
	p := pages.NewSetup(a.Pages.Common(c, s), message)
	domains, _ := get(s, "domains").([]any)
	p.Domains = []string{}
	for _, v := range domains {
		if name, ok := v.(string); ok {
			p.Domains = append(p.Domains, name)
		}
	}
	p.CertResolver = text(s, "cert_resolver")
	p.TraefikAPIURL = text(s, "traefik_api_url")
	p.TempPasswordMode = temporary(s)
	p.DetectedDomain, p.DetectedService, p.DetectedEntryPoint, p.DetectedTabs = d.domain, d.service, d.entryPoint, d.tabs
	return a.Pages.Reply(c, p)
}

func temporary(s yamlrt.Map) bool { return on(s, "must_change_password") && on(s, "password_hash") }
