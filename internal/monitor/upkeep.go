package monitor

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const (
	geoipStale = 35 * 24 * time.Hour
	maxReason  = 300
)

var (
	errGeoIPPath = errors.New("the path of the GeoIP database could not be checked")
	errConfigs   = errors.New("the list of config files could not be read")
)

func (c *Checks) checkGeoIP(ctx context.Context, s *State) ([]Alert, error) {
	draft := s.Draft("geoip")
	fresh := func() ([]Alert, error) {
		draft.Set("stale", false)
		s.Commit(draft)
		return nil, nil
	}
	if !settings.Truthy(get(c.cycle().settings, "geoip_enabled")) {
		return fresh()
	}
	path, ok := c.GeoIP.Path()
	if !ok || path == "" {
		return nil, errGeoIPPath
	}
	stale := func() bool {
		st, err := os.Stat(path)
		return err != nil || c.clock().Sub(st.ModTime()) > geoipStale
	}
	if !stale() {
		return fresh()
	}
	before, _ := draft.Get("stale")
	month, ok, told := c.GeoIP.Refresh(ctx, c.Info, stale)
	if !ok && (told || stopped(ctx)) {
		return nil, nil
	}
	draft.Set("stale", !ok)
	s.Commit(draft)
	switch {
	case ok && !told:
		return []Alert{alert("success", "update", "", say("GeoIP database updated to DB-IP %(version)s", p("version", month)))}, nil
	case ok || settings.Truthy(before):
		return nil, nil
	}
	return []Alert{alert("warning", "update", "", say("GeoIP database is out of date and could not be updated: %(error)s", p("error", tidy(month, maxReason))))}, nil
}

var unwritable = map[string]string{
	"Configuration":  "Configuration storage at %(path)s is not writable, so settings, backups and scheduled checks will not survive a restart (%(error)s)",
	"Backups":        "Backups storage at %(path)s is not writable, so settings, backups and scheduled checks will not survive a restart (%(error)s)",
	"Dynamic config": "Dynamic config storage at %(path)s is not writable, so settings, backups and scheduled checks will not survive a restart (%(error)s)",
	"Static config":  "Static config storage at %(path)s is not writable, so settings, backups and scheduled checks will not survive a restart (%(error)s)",
}

func unwritableText(f Problem) *i18n.Spec {
	if id := unwritable[f.Label]; id != "" {
		return say(id, p("path", f.Path), p("error", f.Error))
	}
	return say("%(label)s storage at %(path)s is not writable, so settings, backups and scheduled checks will not survive a restart (%(error)s)",
		p("label", f.Label), p("path", f.Path), p("error", f.Error))
}

func (c *Checks) probeStorage() (found []Problem, err error) {
	list, ok := c.Configs()
	if !ok {
		return nil, errConfigs
	}
	return c.Storage.Problems(list.Paths), nil
}

func (c *Checks) checkStorage(_ context.Context, s *State) ([]Alert, error) {
	probe := c.probe
	if probe == nil {
		probe = c.probeStorage
	}
	found, err := probe()
	if err != nil {
		return nil, err
	}
	draft := s.Draft("storage")
	broken := map[string]bool{}
	state := yamlrt.Map{}
	var out []Alert
	for _, f := range found {
		if broken[f.Path] {
			continue
		}
		broken[f.Path] = true
		state = append(state, yamlrt.Item{Key: f.Path, Value: f.Error})
		if before, _ := draft.Get(f.Path); !settings.Truthy(before) {
			out = append(out, alert("error", "config", "", unwritableText(f)))
		}
	}
	for _, it := range draft.items() {
		if !broken[it.Key] {
			out = append(out, alert("success", "config", "", say("Storage at %(path)s is writable again", p("path", it.Key))))
		}
	}
	draft.Replace(state)
	s.Commit(draft)
	return out, nil
}
