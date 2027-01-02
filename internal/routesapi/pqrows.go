package routesapi

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/routes"
)

type pqRow struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Hosts   []string `json:"hosts"`
	State   string   `json:"state"`
	Can     bool     `json:"can"`
	Keep    bool     `json:"keep"`
	Listed  bool     `json:"listed"`
	SignIn  bool     `json:"signIn"`
	May     bool     `json:"maySignIn"`
	Why     string   `json:"why"`
	Label   string   `json:"label"`
	Profile string   `json:"profile"`
	Seen    []pqSeen `json:"seen"`
}

func (p *pqSetting) returned(id string) bool {
	name, source, _ := strings.Cut(id, "@")
	return source == "file" && slices.Contains(p.note.Returned, name)
}

func (p *pqSetting) rows(days *pqDays, c *gate.Call) (rows []pqRow, chosen []string) {
	rows = []pqRow{}
	remembered := p.note.Chosen || p.strictNow()
	for _, s := range p.sites {
		name, _, _ := strings.Cut(s.ID, "@")
		r := pqRow{ID: s.ID, Name: name, Hosts: append([]string{}, s.Hosts...), State: s.State, Label: s.Label, Profile: s.Profile, Can: s.CanOpen || s.CanClose, SignIn: slices.Contains(p.signs, s.ID), May: slices.Contains(p.maybe, s.ID), Seen: []pqSeen{}}
		if s.Why != nil && !r.Can {
			r.Why = i18n.Render(s.Why, c.T())
		}
		r.Seen = days.seen(s.Routes, c.T())
		r.Keep = s.State == routes.SiteOpen || s.CanOpen && len(r.Seen) > 0 && !remembered
		if s.State == routes.SiteOpen && r.Can && !p.strictNow() && slices.ContainsFunc(s.Routes, p.returned) {
			r.Keep = false
		}
		r.Listed = s.State == routes.SiteOpen || len(r.Seen) > 0 || r.SignIn || r.May
		if rows = append(rows, r); r.Keep {
			chosen = append(chosen, s.ID)
		}
	}
	return rows, chosen
}
