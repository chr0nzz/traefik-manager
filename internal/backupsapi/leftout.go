package backupsapi

import (
	"path"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/gitbackup"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
)

type leftOut struct {
	name string
	why  func(t *i18n.Translations) string
}

type leftFiles []leftOut

func (l *leftFiles) add(name string, s *i18n.Spec) {
	*l = append(*l, leftOut{name, func(t *i18n.Translations) string { return i18n.Render(s, t) }})
}

func (l *leftFiles) byGit(file string, why gitbackup.LeftOut) {
	name := path.Base(file)
	switch why {
	case gitbackup.LeftIgnored:
		l.add(name, spec("%(file)s is excluded by the .gitignore of the backup repository", param("file", name)))
	default:
		l.add(name, spec("%(file)s has a name that git cannot use", param("file", name)))
	}
}

func named(f agentcfg.Unreadable) func(*i18n.Translations) string {
	return func(t *i18n.Translations) string {
		why := f.Reason(t)
		if !strings.Contains(why, f.Name) {
			why = f.Name + ": " + why
		}
		return why
	}
}

func (l leftFiles) tell(c *gate.Call, body map[string]any) {
	if len(l) == 0 {
		return
	}
	names, why := []any{}, []string{}
	for _, f := range l {
		names = append(names, f.name)
		why = append(why, strings.TrimSuffix(f.why(c.T()), "."))
	}
	body["skipped"] = names
	body["warning"] = tr(c, spec("Not pushed: %(reasons)s", param("reasons", strings.Join(why, "; "))))
}

func addWarning(body map[string]any, text string) {
	if had, _ := body["warning"].(string); had != "" {
		text = had + "\n" + text
	}
	body["warning"] = text
}

func nameList(names []string) []any {
	slices.Sort(names)
	out := []any{}
	for _, name := range slices.Compact(names) {
		out = append(out, name)
	}
	return out
}

func joined(names []any) string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i], _ = name.(string)
	}
	return strings.Join(out, ", ")
}
