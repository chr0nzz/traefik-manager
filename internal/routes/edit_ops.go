package routes

import (
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

var protos = []string{"http", "tcp", "udp"}

func (er *editRun) multi() bool {
	return len(er.r.env.Paths) > 1 || er.r.env.ActiveDir != ""
}

func (er *editRun) configPath() string {
	if first := er.r.env.first; first != "" {
		return first
	}
	if len(er.r.env.Paths) == 0 {
		stop("no config path")
	}
	return er.r.env.Paths[0]
}

func (er *editRun) result() *EditResult {
	return &EditResult{Status: 200, Body: map[string]any{"ok": true}, writes: er.pending, run: er.r}
}

func copyMap(m yamlrt.Map) yamlrt.Map {
	return append(yamlrt.Map{}, m...)
}

func setItem(m yamlrt.Map, key string, v any) yamlrt.Map {
	for i := range m {
		if m[i].Key == key {
			m[i].Value = v
			return m
		}
	}
	return append(m, yamlrt.Item{Key: key, Value: v})
}

func delItem(m yamlrt.Map, key string) yamlrt.Map {
	for i := range m {
		if m[i].Key == key {
			return append(m[:i:i], m[i+1:]...)
		}
	}
	stop("pop of a missing key")
	return nil
}

func dictEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case *Dict:
		return x.Len() == 0
	case string:
		if x == "" {
			return true
		}
	case []any:
		if len(x) == 0 {
			return true
		}
	}
	stop("dict of a value that is not a map")
	return false
}

func Toggle(env *EditEnv, routeID string, enable bool) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult {
		if enable {
			_, name := splitID(routeID)
			key, told := er.storedKey("", routeID, storedPlace{shown: er.shownAs(er.r.env.File), there: func(file, name string) ([]*Dict, *EditResult) {
				files := er.r.filesThere(file)
				configs := make([]*Dict, len(files))
				for i, path := range files {
					configs[i] = er.file(path).data
				}
				if len(files) == 0 {
					return nil, er.noRoute(name)
				}
				return configs, nil
			}, clash: func(own string) bool {
				_, clash := er.r.askedFile(own)
				return clash
			}})
			if told != nil {
				return told
			}
			routeID = key
			if res := er.switchedOn(routeID, name, func() []*Dict { return er.readable(er.r.env.Paths) }); res != nil {
				return res
			}
			return er.enable(routeID)
		}
		return er.disable(routeID)
	}, routeID)
}

func (er *editRun) disabledTwin(key, name, proto string) string {
	raw, _ := er.env.Disabled.Get(key)
	saved, ok := raw.(yamlrt.Map)
	if !ok {
		return ""
	}
	kept := mapGet(saved, "protocol", "http")
	return er.msg("%(name)s was not switched off: a disabled %(kept)s route with the same id is saved, and this %(live)s route would replace it. Delete or rename the disabled one first",
		p("name", name), p("kept", strings.ToUpper(settings.PyStr(kept))), p("live", strings.ToUpper(proto)))
}

func (er *editRun) disable(routeID string) *EditResult {
	cfPrefix, rname := splitID(routeID)
	search := er.r.env.Paths
	file, clash := er.r.askedFile(cfPrefix)
	if clash {
		return er.noRoute(rname)
	}
	if file != "" {
		if search = er.r.filesThere(file); len(search) == 0 {
			return er.offAlready("", routeID, rname, er.keptIn(er.r.env.File))
		}
	}
	var (
		proto  string
		target *rawFile
		router removed
	)
	types, res := er.switchedOff(routeID, rname, er.readable(search), search, er.keptIn(er.r.env.File))
	if res != nil {
		return res
	}
	if live := er.holding(search, rname, types); len(live) > 1 {
		return er.turnedDown(severalFiles(rname, er.r.labels(live), "configFile"))
	}
	for _, p := range search {
		f := er.file(p)
		for _, prot := range types {
			routers := getDict(getDict(f.data, prot), "routers")
			if routers.Has(rname) {
				proto, target = prot, f
				router = er.pop(f, routers, []string{prot, "routers"}, rname)
				break
			}
		}
		if proto != "" {
			break
		}
	}
	if proto == "" {
		er.hiddenIn()
		if er.r.env.File != "" {
			return er.offAlready("", routeID, rname, er.keptIn(er.r.env.File))
		}
		return er.result()
	}
	if msg := er.disabledTwin(routeID, rname, proto); msg != "" {
		return er.refused(409, msg)
	}
	rd, ok := router.value.(*Dict)
	if !ok {
		stop("dict of a router that is not a map")
	}
	routerText, _ := er.ownText(target, snapshotValue(rd, target.tmpl), proto, "routers", rname)
	serviceText := ""
	svcName := svcKey(rd.GetOr("service", rname))
	block := getDict(target.data, proto)
	shared := er.shared(target.data, svcName, rname, er.localOthers(target.path))
	services := getDict(block, "services")
	var svcVal any
	if services.Has(svcName) {
		if shared {
			svcVal = services.M[svcName]
		} else {
			svcVal = er.pop(target, services, []string{proto, "services"}, svcName).value
		}
		if svcVal == nil {
			stop("dict of None")
		}
	}
	svcPath := ""
	svcTmpl := target.tmpl
	if !dictEmpty(svcVal) {
		serviceText, _ = er.ownText(target, snapshotValue(svcVal, svcTmpl), proto, "services", svcName)
	}
	if dictEmpty(svcVal) {
		svcVal = nil
		for _, p := range er.r.env.Paths {
			if p == target.path {
				continue
			}
			other := er.file(p)
			oservices := getDict(getDict(other.data, proto), "services")
			if !oservices.Has(svcName) {
				continue
			}
			svcPath = p
			if shared {
				svcVal = oservices.M[svcName]
			} else {
				svcVal = er.pop(other, oservices, []string{proto, "services"}, svcName).value
				if svcVal == nil {
					stop("dict of None")
				}
				er.save(other)
			}
			svcTmpl = other.tmpl
			if svcVal == nil {
				stop("dict of None")
			}
			if !dictEmpty(svcVal) {
				serviceText, _ = er.ownText(other, snapshotValue(svcVal, svcTmpl), proto, "services", svcName)
			}
			break
		}
	}
	var svcSnap any = yamlrt.Map{}
	if !dictEmpty(svcVal) {
		svcSnap = snapshotValue(svcVal, svcTmpl)
	}
	routerSnap := snapshotValue(rd, target.tmpl)
	cf := ""
	if er.multi() {
		cf = er.r.label(target.path)
	}
	svcCF := cf
	if svcPath != "" && er.multi() {
		svcCF = er.r.label(svcPath)
	}
	snap := yamlrt.Map{{Key: "protocol", Value: proto}, {Key: "router", Value: routerSnap}, {Key: "service", Value: svcSnap},
		{Key: "configFile", Value: cf}, {Key: "serviceConfigFile", Value: svcCF}}
	er.save(target)
	res = er.result()
	res.DisabledAfter = setItem(copyMap(er.env.Disabled), routeID, withSource(snap, routerText, serviceText))
	res.SaveDisabled = true
	return res
}

func (er *editRun) resolveOrFallback(f any) string {
	if f == nil {
		return er.configPath()
	}
	s, ok := f.(string)
	if !ok {
		if !truthy(f) {
			return er.configPath()
		}
		stop("config file name is not text")
	}
	if s == "" {
		return er.configPath()
	}
	p := er.r.resolve(s)
	if p == "" {
		safe := s
		if !strings.HasSuffix(s, ".yml") && !strings.HasSuffix(s, ".yaml") {
			safe = s + ".yml"
		}
		dir := pyDirname(er.configPath())
		if dir == "" {
			dir = "."
		}
		candidate := pyJoin(dir, safe)
		p = er.configPath()
		if er.r.env.ActiveDir != "" {
			base := er.r.realpath(er.r.env.ActiveDir)
			if strings.HasPrefix(er.r.realpath(candidate), base+"/") {
				if er.r.env.OwnState == nil || er.r.env.OwnState(candidate) {
					refuse("raw_file_unlisted", map[string]any{"file": pyBasename(candidate)})
				}
				p = candidate
			}
		}
	}
	if p == "" {
		return er.configPath()
	}
	return p
}

func pyJoin(a, b string) string {
	if strings.HasPrefix(b, "/") {
		return b
	}
	if a == "" || strings.HasSuffix(a, "/") {
		return a + b
	}
	return a + "/" + b
}

func plainSnapshot(v any) any {
	switch x := v.(type) {
	case yamlrt.Map, []any, nil, bool, int64, float64, string:
		return x
	case int:
		return int64(x)
	}
	stop("snapshot value type")
	return nil
}

func checkPlain(v any) {
	switch x := v.(type) {
	case yamlrt.Map:
		for _, it := range x {
			checkPlain(it.Value)
		}
	case []any:
		for _, e := range x {
			checkPlain(e)
		}
	case nil, bool, int64, float64, string:
	default:
		stop("snapshot value type")
	}
}

func holdsTemplate(v any) bool {
	switch x := v.(type) {
	case yamlrt.Map:
		for _, it := range x {
			if holdsTemplate(it.Key) || holdsTemplate(it.Value) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if holdsTemplate(e) {
				return true
			}
		}
	case string:
		_, m := yamlrt.SanitizeTemplates(x)
		return len(m) > 0
	}
	return false
}

func mapGet(m yamlrt.Map, key string, def any) any {
	if v, ok := m.Get(key); ok {
		return v
	}
	return def
}

func setdefaultMap(e *editDoc, d *Dict, n *yaml.Node, key, top string) (*Dict, *yaml.Node) {
	return e.setdefault(d, n, key, top)
}

func (er *editRun) putBack(f *rawFile, proto, svcName string, svc any) bool {
	if !settings.Truthy(svc) {
		return false
	}
	e := er.editor(f)
	block, bn := setdefaultMap(e, f.data, e.root(), proto, proto)
	services, sn := setdefaultMap(e, block, bn, "services", proto)
	if services.Has(svcName) {
		return false
	}
	er.setValue(e, services, sn, svcName, svc, proto)
	return true
}

func (er *editRun) setValue(e *editDoc, d *Dict, n *yaml.Node, key string, v any, top string) {
	if er.text {
		v = looseValue(v)
	} else {
		checkPlain(v)
	}
	node, err := yamlrt.FromValue(v)
	if err != nil {
		stop("value node")
	}
	conv := FromPlain(v)
	if d.Has(key) {
		d.Set(key, conv)
		if er.entity {
			if !e.doc.Replace(n, key, node) {
				stop("node out of step")
			}
		} else if err := e.doc.Set(n, key, v); err != nil {
			stop("set node")
		}
		e.dirty[top] = true
		return
	}
	d.Set(key, conv)
	if err := e.doc.SetNode(n, yamlrt.NewKey(key), node); err != nil {
		stop("set node")
	}
	e.dirty[top] = true
}

func (er *editRun) enable(routeID string) *EditResult {
	_, rname := splitID(routeID)
	raw, ok := er.env.Disabled.Get(routeID)
	if !ok {
		return er.result()
	}
	saved, ok := raw.(yamlrt.Map)
	if !ok {
		stop("snapshot is not a map")
	}
	if !er.text {
		checkPlain(saved)
		if holdsTemplate(saved) || mapGet(saved, sourceKey, nil) != nil {
			stop("enabling a route with templates: v1 writes them quoted")
		}
	}
	proto, ok := mapGet(saved, "protocol", "http").(string)
	if !ok {
		stop("protocol is not text")
	}
	router, ok := mapGet(saved, "router", yamlrt.Map{}).(yamlrt.Map)
	if !ok {
		stop("router snapshot is not a map")
	}
	svcName := svcKey(mapGet(router, "service", rname))
	svc := mapGet(saved, "service", yamlrt.Map{})
	cf := mapGet(saved, "configFile", "")
	svcCF := mapGet(saved, "serviceConfigFile", cf)
	texts, hidden := er.hostTexts()
	if res := er.liveTwin(rname, proto, texts, hidden); res != nil {
		return res
	}
	targetPath := ""
	if place, isText := cf.(string); isText && er.r.env.File != "" && er.shownAs(er.r.env.File)(place) {
		targetPath = er.r.env.Paths[0]
	} else {
		targetPath = er.resolveOrFallback(cf)
	}
	target := er.file(targetPath)
	e := er.editor(target)
	block, bn := setdefaultMap(e, target.data, e.root(), proto, proto)
	routers, rn := setdefaultMap(e, block, bn, "routers", proto)
	saved, same, after := er.ownBack("", rname, proto, saved, texts)
	er.setValue(e, routers, rn, rname, mapGet(saved, "router", router), proto)
	if same {
		er.useSaved(target, saved, "router", proto, "routers", rname)
	}
	for _, v := range []any{cf, svcCF} {
		if _, isStr := v.(string); v != nil && !isStr {
			stop("config file name is not text")
		}
	}
	sameFile := svcCF == cf || !settings.Truthy(svcCF)
	if sameFile {
		er.useSaved(target, saved, "service", proto, "services", svcName)
		er.putBack(target, proto, svcName, svc)
		er.save(target)
	} else {
		er.save(target)
		svcPath := er.resolveOrFallback(svcCF)
		if svcPath == targetPath && !er.text {
			stop("service file is the route file")
		}
		sf := er.file(svcPath)
		er.useSaved(sf, saved, "service", proto, "services", svcName)
		if er.putBack(sf, proto, svcName, svc) {
			er.save(sf)
		}
	}
	res := er.result()
	res.DisabledAfter = delItem(copyMap(er.env.Disabled), routeID)
	res.SaveDisabled = true
	after(res)
	return res
}
