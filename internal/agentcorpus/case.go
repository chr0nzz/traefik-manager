package agentcorpus

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"time"
)

type File struct {
	Text string
	Mode os.FileMode
	Link string
	Dir  bool
	Pipe bool
}

type Tree map[string]File

func text(s string) File                { return File{Text: s, Mode: 0o644} }
func mode(m os.FileMode, s string) File { return File{Text: s, Mode: m} }
func link(target string) File           { return File{Link: target} }
func folder(m os.FileMode) File         { return File{Dir: true, Mode: m} }
func (t Tree) with(path string, f File) Tree {
	out := Tree{}
	for k, v := range t {
		out[k] = v
	}
	out[path] = f
	return out
}

type Env map[string]string

func (e Env) with(more ...string) Env {
	out := Env{}
	for k, v := range e {
		out[k] = v
	}
	for i := 0; i < len(more); i += 2 {
		out[more[i]] = more[i+1]
	}
	return out
}

type Reply struct {
	Status int
	Header map[string]string
	Body   string
	Wait   time.Duration
	Drop   bool
	Cut    bool
	Hang   bool
}

type Script map[string][]Reply

func (s Script) with(more Script) Script {
	out := Script{}
	for k, v := range s {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func body(s string) []Reply             { return []Reply{{Body: s}} }
func status(code int, s string) []Reply { return []Reply{{Status: code, Body: s}} }

type Service struct {
	Script     Script
	TLS        bool
	ClientCert bool
	Socket     string
}

type Commit struct {
	Message string
	Files   map[string]string
	Links   map[string]string
}

type Remote struct {
	Branch   string
	Commits  []Commit
	User     string
	Token    string
	ReadOnly bool
	Moved    bool
	Status   int
	Clone    bool
}

type Step struct {
	Do      string
	Body    string
	Key     string
	Header  map[string]string
	Chunked bool
	Declare int
	Change  Tree
	Remove  []string
	Pause   time.Duration
	Fresh   bool
	Within  time.Duration
	Until   string
	Wait    string
}

type Case struct {
	Name    string
	Area    string
	Also    []string
	Files   Tree
	Env     Env
	Traefik *Service
	LAPI    *Service
	Docker  *Service
	Proxy   *Service
	Git     *Remote
	Steps   []Step
	Perms   bool
}

func (c *Case) ID() string { return c.Area + "/" + c.Name }

func get(path string) Step                 { return Step{Do: "GET " + path} }
func post(path, body string) Step          { return Step{Do: "POST " + path, Body: body} }
func remove(path string) Step              { return Step{Do: "DELETE " + path} }
func (s Step) fresh() Step                 { s.Fresh = true; return s }
func (s Step) wait(what string) Step       { s.Wait = what; return s }
func (s Step) until(what string) Step      { s.Until = what; return s }
func (s Step) within(d time.Duration) Step { s.Within = d; return s }
func (s Step) after(d time.Duration) Step  { s.Pause = d; return s }
func (s Step) change(t Tree) Step          { s.Change = t; return s }
func (s Step) delete(paths ...string) Step { s.Remove = paths; return s }
func (s Step) as(key string) Step          { s.Key = key; return s }

func object(kv ...any) string {
	m := map[string]any{}
	for i := 0; i < len(kv); i += 2 {
		m[kv[i].(string)] = kv[i+1]
	}
	b, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}
	return string(b)
}

const BuiltIn = "server"

var areaPrefixes = []struct{ prefix, area string }{
	{"/api/configs", "configs"},
	{"/api/static/status", "restart"},
	{"/api/static/restart", "restart"},
	{"/api/static", "static"},
	{"/api/traefik/plugins", "static"},
	{"/api/traefik/logs", "logs"},
	{"/api/traefik/certs", "certs"},
	{"/api/traefik/", "traefik"},
	{"/api/backup/git/", "git"},
	{"/api/backup", "backups"},
	{"/api/restore/", "backups"},
	{"/api/crowdsec/", "crowdsec"},
	{"/api/routes/", "rawroutes"},
}

func AreaOf(path string) string {
	for _, p := range areaPrefixes {
		if strings.HasPrefix(path, p.prefix) {
			return p.area
		}
	}
	return BuiltIn
}

func Areas() []string {
	seen := map[string]bool{BuiltIn: true}
	for _, p := range areaPrefixes {
		seen[p.area] = true
	}
	return sorted(seen)
}

func (c *Case) Needs() []string {
	seen := map[string]bool{c.Area: true}
	for _, a := range c.Also {
		seen[a] = true
	}
	if c.Area != BuiltIn {
		for _, s := range c.Steps {
			_, path, _ := strings.Cut(s.Do, " ")
			seen[AreaOf(path)] = true
		}
	}
	return sorted(seen)
}

func sorted[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func Cases() []*Case {
	var all []*Case
	for _, group := range []struct {
		area  string
		cases []Case
	}{
		{BuiltIn, serverCases()}, {"configs", configsCases()}, {"static", staticCases()}, {"backups", backupsCases()}, {"rawroutes", rawCases()},
		{"traefik", traefikCases()}, {"logs", logsCases()}, {"restart", restartCases()}, {"certs", certsCases()}, {"crowdsec", crowdsecCases()}, {"git", gitCases()},
	} {
		for i := range group.cases {
			c := group.cases[i]
			c.Area = group.area
			all = append(all, &c)
		}
	}
	return all
}
