package routes

import (
	"regexp"
	"slices"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/dynconfig"
	"github.com/chr0nzz/traefik-manager/internal/pyurl"
)

const SelfRouteFile = "traefik-manager-self.yml"

const pySpace = `[\t\n\x0b\f\r\x1c-\x1f \x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var ruleHost = regexp.MustCompile("(!?)" + pySpace + "*Host\\(`([^`]+)`\\)")

func RuleHosts(rule string) []string {
	var out []string
	for _, m := range ruleHost.FindAllStringSubmatch(rule, -1) {
		if m[1] != "!" {
			out = append(out, m[2])
		}
	}
	return out
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

type FoundSelfRoute struct {
	Domain, ServiceURL, RouterName, EntryPoint string
}

func FindSelfRoute(files []*Parsed, hostname string) *FoundSelfRoute {
	for _, f := range files {
		if f.ReadError || f.Error != nil || slices.Contains(f.Dropped, "http.services") && f.Lost {
			continue
		}
		if found := findInFile(f.Display, hostname); found != nil {
			return found
		}
	}
	return nil
}

func findInFile(data *Dict, hostname string) *FoundSelfRoute {
	http := asDict(data.GetOr("http", nil))
	routers, services := asDict(http.GetOr("routers", nil)), asDict(http.GetOr("services", nil))
	for _, name := range routers.Keys {
		router, ok := routers.M[name].(*Dict)
		if !ok {
			return nil
		}
		hosts := RuleHosts(showStr(orStr(router.GetOr("rule", ""))))
		if len(hosts) == 0 || pyurl.PyLower(hosts[0]) != hostname {
			continue
		}
		service, isText := orStr(router.GetOr("service", nil)).(string)
		svc, ok1 := orDict(services.GetOr(svcKey(service), nil)).(*Dict)
		if !isText || !ok1 {
			return nil
		}
		lb, ok2 := orDict(svc.GetOr("loadBalancer", nil)).(*Dict)
		if !ok2 {
			return nil
		}
		servers, ok3 := orList(lb.GetOr("servers", nil)).([]any)
		if !ok3 {
			return nil
		}
		found := &FoundSelfRoute{Domain: hostname, RouterName: name, EntryPoint: "websecure"}
		for _, entry := range servers {
			server, ok := entry.(*Dict)
			if !ok {
				return nil
			}
			if url := server.GetOr("url", nil); showTrue(url) {
				found.ServiceURL = showStr(url)
				break
			}
		}
		switch eps := orList(router.GetOr("entryPoints", nil)).(type) {
		case *Dict:
			return nil
		case string:
			found.EntryPoint = eps
		case []any:
			if len(eps) > 0 {
				found.EntryPoint = showStr(eps[0])
			}
		}
		return found
	}
	return nil
}

type SelfRoute struct {
	Was                                                      string
	Domain, ServiceURL, CertResolver, RouterName, EntryPoint string
}

func selfRouter(in SelfRoute) *Dict {
	r := NewDict()
	r.Set("rule", "Host(`"+in.Domain+"`)")
	ep := in.EntryPoint
	if ep == "" {
		ep = "websecure"
	}
	r.Set("entryPoints", []any{ep})
	r.Set("service", in.RouterName)
	tls := NewDict()
	if in.CertResolver != "" && strings.ToLower(in.CertResolver) != "none" {
		tls.Set("certResolver", in.CertResolver)
	}
	r.Set("tls", tls)
	return r
}

func (er *editRun) keepOpen(path string, in SelfRoute, router *Dict, whole bool, data *Dict) {
	text, there := readRegularFile(path)
	if !there {
		return
	}
	old, err := ParseTextContext(er.r.env.Ctx, NewBudget(), path, text)
	if err != nil || old.Unusable() {
		return
	}
	routers := sectionOf(old.Display, "http", "routers")
	before := in.RouterName
	if !routers.Has(before) {
		before = in.Was
	}
	tls := asDict(asDict(routers.M[before]).GetOr("tls", nil))
	if open := openOf(tls); open != "" {
		asDict(router.GetOr("tls", nil)).Set("options", open)
	}
	if section, isMap := old.Display.GetOr("tls", nil).(*Dict); whole && isMap && section.Len() > 0 {
		put(data, "tls", copyOf(section))
	}
}

func openOf(tls *Dict) string {
	for _, name := range []string{SharedProfile, OpenProfile} {
		if (svcRef{in: tls, key: "options"}).names(name) {
			return name
		}
	}
	return ""
}

func selfService(in SelfRoute) *Dict {
	server := NewDict()
	server.Set("url", in.ServiceURL)
	lb := NewDict()
	lb.Set("servers", []any{server})
	svc := NewDict()
	svc.Set("loadBalancer", lb)
	return svc
}

func setdefaultDict(d *Dict, k string) *Dict {
	if v, ok := d.Get(k); ok {
		x, isDict := v.(*Dict)
		if !isDict {
			stop("setdefault on a value that is not a map")
		}
		return x
	}
	nd := NewDict()
	put(d, k, nd)
	return nd
}

func noBackupResult(er *editRun) *EditResult {
	res := er.result()
	for i := range res.writes {
		res.writes[i].noBackup = true
	}
	return res
}

func WriteSelfRouteFile(env *EditEnv, path string, in SelfRoute) (res *EditResult, err error) {
	defer guard(&err, nil)
	er := newEditRun(env)
	f := &rawFile{path: path, data: NewDict(), doc: dynconfig.Empty()}
	er.r.files[path] = f
	t := er.track(f)
	routers := NewDict()
	router := selfRouter(in)
	er.keepOpen(path, in, router, true, f.data)
	routers.Set(in.RouterName, router)
	services := NewDict()
	services.Set(in.RouterName, selfService(in))
	http := NewDict()
	http.Set("routers", routers)
	http.Set("services", services)
	put(f.data, "http", http)
	t.finish()
	er.saveWith(f, false)
	er.pending[len(er.pending)-1].log = ""
	er.pending[len(er.pending)-1].known = false
	return noBackupResult(er), nil
}

func WriteSelfRouteInto(env *EditEnv, path string, in SelfRoute) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.selfRouteInto(path, in) }, in.RouterName)
}

func (er *editRun) selfRouteInto(path string, in SelfRoute) *EditResult {
	f := er.file(path)
	if f.unmapped {
		res := er.result()
		res.Status = 409
		msg := er.r.unreadableMsg(path)
		res.Body = map[string]any{"ok": false, "error": msg, "message": msg}
		res.writes = nil
		return res
	}
	t := er.track(f)
	http := setdefaultDict(f.data, "http")
	router := selfRouter(in)
	er.keepOpen(path, in, router, false, nil)
	put(setdefaultDict(http, "routers"), in.RouterName, router)
	put(setdefaultDict(http, "services"), in.RouterName, selfService(in))
	t.finish()
	er.saveWith(f, false)
	return noBackupResult(er)
}

func DeleteSelfRouteFrom(env *EditEnv, path, routerName string) (*EditResult, error) {
	return env.attempt(func(er *editRun) *EditResult { return er.selfRouteDelete(path, routerName) }, routerName)
}

func (er *editRun) selfRouteDelete(path, routerName string) *EditResult {
	f := er.file(path)
	if f.unmapped {
		res := er.result()
		res.Status = 409
		msg := er.r.unreadableMsg(path)
		res.Body = map[string]any{"ok": false, "error": msg, "message": msg}
		res.writes = nil
		return res
	}
	t := er.track(f)
	if v, ok := f.data.Get("http"); ok {
		http, isDict := v.(*Dict)
		if !isDict {
			stop("http is not a map")
		}
		for _, sec := range []string{"routers", "services"} {
			sv, ok := http.Get(sec)
			if !ok {
				continue
			}
			sd, isDict := sv.(*Dict)
			if !isDict {
				stop("section is not a map")
			}
			popKey(sd, routerName)
		}
	}
	t.finish()
	er.save(f)
	return noBackupResult(er)
}
