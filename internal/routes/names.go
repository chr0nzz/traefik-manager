package routes

import "sort"

func (p *Parsed) Unusable() bool { return p.ReadError || p.Error != nil || p.Lost }

func TypesNamed(p *Parsed, name string) []string { return typesOf(name, p.Display) }

func RouterNames(files []*Parsed) []string {
	seen := map[string]bool{}
	for _, p := range files {
		for _, proto := range protos {
			for _, name := range asDict(asDict(p.Display.GetOr(proto, nil)).GetOr("routers", nil)).Keys {
				seen[name] = true
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
