package routes

import (
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/agenterrors"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const takenDepth = 20

type entryNames struct {
	names []string
	path  []string
	id    string
	taken func(er *editRun, msg string) *EditResult
}

func (er *editRun) refusedBeforeV1(agent *SaveAgent, chosen string, checks ...entryNames) (res *EditResult) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
		}
	}()
	roots := er.looseRoots(agent, chosen)
	for _, c := range checks {
		for _, name := range c.names {
			if name != "" && slices.ContainsFunc(roots, func(n *yaml.Node) bool { return looseHas(n, append(slices.Clone(c.path), name)) }) {
				return c.taken(er, er.msg(c.id, p("name", name)))
			}
		}
	}
	return nil
}

func (er *editRun) looseRoots(agent *SaveAgent, chosen string) []*yaml.Node {
	var roots []*yaml.Node
	add := func(read func() (string, bool)) {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(bail); !ok {
					panic(r)
				}
			}
		}()
		if text, ok := read(); ok {
			if n := er.looseRoot(text); n != nil {
				roots = append(roots, n)
			}
		}
	}
	if agent != nil {
		if agent.Texts != nil {
			for _, f := range agent.Texts() {
				add(func() (string, bool) { return f[1], len(f[1]) <= MaxFileBytes })
			}
		}
		return roots
	}
	paths := slices.Clone(er.r.env.Paths)
	if place, ok := er.placed(chosen, false); ok && !slices.Contains(paths, place) {
		paths = append(paths, place)
	}
	for _, path := range paths {
		add(func() (string, bool) {
			b, ok := readRegular(path)
			return string(b), ok
		})
	}
	return roots
}

func (er *editRun) looseRoot(text string) *yaml.Node {
	hidden, _ := yamlrt.SanitizeTemplates(normalized([]byte(strings.TrimPrefix(text, "\ufeff"))))
	er.r.budget.spend(rawByteCost * (len(text) + len(hidden)))
	doc, _, ok := countedDocument(er.r.budget, hidden)
	if !ok || len(doc.Content) == 0 {
		return nil
	}
	return doc.Content[0]
}

func looseHas(n *yaml.Node, path []string) bool {
	return len(path) == 0 || slices.ContainsFunc(looseValues(n, path[0], 0), func(v *yaml.Node) bool { return looseHas(v, path[1:]) })
}

func target(n *yaml.Node) *yaml.Node {
	for hops := 0; n != nil && n.Kind == yaml.AliasNode && hops < takenDepth; hops++ {
		n = n.Alias
	}
	return n
}

func looseValues(n *yaml.Node, key string, depth int) []*yaml.Node {
	return matchingValues(n, func(k string) bool { return k == key }, depth)
}

func staticValues(n *yaml.Node, key string) []*yaml.Node {
	return matchingValues(n, func(k string) bool { return strings.EqualFold(k, key) }, 0)
}

func matchingValues(n *yaml.Node, match func(string) bool, depth int) (out []*yaml.Node) {
	if n = target(n); n == nil || depth > takenDepth {
		return nil
	}
	if n.Kind == yaml.SequenceNode {
		for _, item := range n.Content {
			out = append(out, matchingValues(item, match, depth+1)...)
		}
		return out
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := target(n.Content[i])
		switch {
		case k != nil && k.Kind == yaml.ScalarNode && match(k.Value):
			out = append(out, n.Content[i+1])
		case k != nil && k.Kind == yaml.ScalarNode && k.Value == "<<":
			out = append(out, matchingValues(n.Content[i+1], match, depth+1)...)
		}
	}
	return out
}

func looseProto(er *editRun, content, sent string) (protos []string) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
			protos = []string{"http", "tcp"}
		}
	}()
	root := er.looseRoot(content)
	if root == nil {
		return []string{"http", "tcp"}
	}
	for _, proto := range []string{"http", "tcp"} {
		if len(root.Content) == 2 && len(looseValues(root, proto, 0)) > 0 {
			return []string{proto}
		}
	}
	return []string{orText(sent, "http")}
}

const routeLive = "%(name)s was not switched on: %(file)s already has a live %(proto)s route with that name, and switching this one on would replace it. Delete or rename the live one first"

func (er *editRun) liveTwin(name, proto string, files [][2]string, hidden []string) *EditResult {
	for _, f := range files {
		live, known := er.liveIn(f[1], proto, name)
		if !known {
			hidden = append(hidden, f[0])
		}
		if live {
			res := er.refused(409, er.msg(routeLive, p("name", name), p("file", pyBasename(f[0])), p("proto", strings.ToUpper(proto))))
			res.Body["code"] = "route_live"
			return res
		}
	}
	if len(hidden) > 0 {
		return er.nameUnchecked(hidden[0], name)
	}
	return nil
}

func (er *editRun) nameUnchecked(path, name string) *EditResult {
	params := map[string]any{"file": pyBasename(path), "name": name}
	res := er.refused(409, agenterrors.Render("raw_name_unchecked", params, er.r.env.T))
	res.Body["error"], res.Body["code"], res.Body["params"] = res.Body["message"], "raw_name_unchecked", params
	return res
}

func (er *editRun) liveIn(text, proto, name string) (live, known bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(bail); !ok {
				panic(r)
			}
			live, known = false, false
		}
	}()
	text = strings.TrimPrefix(text, "\ufeff")
	root := er.looseRoot(text)
	if root == nil {
		return false, true
	}
	_, tmpl := yamlrt.SanitizeTemplates(normalized([]byte(text)))
	restore := fileRestorer(tmpl)
	for _, section := range looseValues(root, proto, 0) {
		for _, routers := range looseValues(section, "routers", 0) {
			if len(matchingValues(routers, func(k string) bool { return restore(k) == name }, 0)) > 0 {
				return true, true
			}
		}
	}
	return false, true
}

func (er *editRun) hostTexts() (texts [][2]string, hidden []string) {
	for _, path := range er.r.env.Paths {
		if unseen(path) {
			hidden = append(hidden, path)
		} else if b, ok := readRegularOrDir(path); ok {
			texts = append(texts, [2]string{path, string(b)})
		}
	}
	return texts, hidden
}

func (as *agentSet) texts() [][2]string {
	var out [][2]string
	for _, name := range as.names {
		out = append(out, [2]string{name, as.files[name].text})
	}
	return out
}
