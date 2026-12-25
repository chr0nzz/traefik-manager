package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Options struct {
	Repo     string
	Contract string
	Fixture  string
	Start    string
	Venv     string
	Only     string
	Keep     bool
	SpecMode string
	Report   string
	Recorded string
	Agent    string
	AgentKey string
	Listen   string
	CAFile   string
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	here, _ := os.Getwd()
	o := &Options{}
	fs.StringVar(&o.Contract, "contract", here, "contract directory")
	fs.StringVar(&o.Repo, "repo", filepath.Dir(here), "repository root the target runs from")
	fs.StringVar(&o.Start, "start", filepath.Join(here, "targets", "python.sh"), "command that starts the target on $TM_PORT")
	fs.StringVar(&o.Venv, "venv", os.ExpandEnv("$HOME/.venvs/traefik-manager/bin"), "directory put first on PATH for the target")
	fs.StringVar(&o.Only, "only", "", "run case files whose name starts with this")
	fs.BoolVar(&o.Keep, "keep", false, "keep temp directories")
	fs.StringVar(&o.SpecMode, "spec", "fail", "openapi findings: fail, warn or off")
	fs.StringVar(&o.Report, "spec-report", "", "write every openapi finding as JSON to this file")
	fs.StringVar(&o.Recorded, "recorded", "", "directory of the recorded answers, recorded/ by default")
	fs.StringVar(&o.Agent, "agent", "", "address of a running agent that answers instead of fixture/services/agent. Needs -recorded")
	fs.StringVar(&o.AgentKey, "agent-key", "", "main key of that agent")
	fs.StringVar(&o.Fixture, "fixture", "", "directory the stub answers from, fixture/ by default")
	fs.StringVar(&o.Listen, "listen", "127.0.0.1:9000", "serve: address of the stub")
	fs.StringVar(&o.CAFile, "ca", "ca.pem", "serve: where to write the certificate of the stub")
	fs.Parse(os.Args[2:])
	if o.Agent != "" && o.Recorded == "" {
		fmt.Fprintln(os.Stderr, "-agent needs -recorded: these answers are not the reference")
		os.Exit(2)
	}
	if o.Recorded == "" {
		o.Recorded = filepath.Join(o.Contract, "recorded")
	}
	if o.Fixture == "" {
		o.Fixture = filepath.Join(o.Contract, "fixture")
	}
	var err error
	code := 0
	switch cmd {
	case "record":
		code, err = run(o, true)
	case "check":
		code, err = run(o, false)
	case "serve":
		_, err = startStubOn(o.Listen, o.Fixture, o.CAFile)
		if err == nil {
			select {}
		}
	case "coverage":
		code, err = coverageOnly(o)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(2)
	}
	os.Exit(code)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: contract record|check|coverage|serve [flags]")
	os.Exit(2)
}

func recordedPath(o *Options, name string) string {
	return filepath.Join(o.Recorded, name+".json")
}

func run(o *Options, record bool) (int, error) {
	files, err := loadCaseFiles(filepath.Join(o.Contract, "cases"), o.Only)
	if err != nil {
		return 0, err
	}
	spec, err := loadSpec(filepath.Join(o.Repo, "static", "openapi.yaml"))
	if err != nil {
		return 0, err
	}
	caDir, err := os.MkdirTemp("", "tm-contract-ca-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(caDir)
	stub, err := startStub(o.Fixture, filepath.Join(caDir, "ca.pem"))
	if err != nil {
		return 0, err
	}
	defer stub.Close()
	if err := stub.UseAgent(o.Agent, o.AgentKey); err != nil {
		return 0, err
	}
	failed, specIssues, total := 0, 0, 0
	type reported struct {
		File string `json:"file"`
		Case string `json:"case"`
		Issue
	}
	report := []reported{}
	for _, cf := range files {
		var want map[string]*Result
		if !record || o.isV1() {
			want, err = readRecorded(recordedPath(o, cf.Name))
			if err != nil && !record {
				return 0, err
			}
		}
		env, err := startEnv(o, cf, stub)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", cf.Name, err)
		}
		for i := range cf.Setup {
			r, err := env.do(&cf.Setup[i])
			if err != nil || r.Status >= 400 {
				env.Close(true)
				return 0, fmt.Errorf("%s: setup %q failed: %v %v (kept %s)", cf.Name, cf.Setup[i].Name, err, statusOf(r), env.Dir)
			}
		}
		var results []*Result
		for i := range cf.Cases {
			c := &cf.Cases[i]
			total++
			r, err := env.do(c)
			if err != nil {
				failed++
				fmt.Printf("FAIL %s / %s: %v\n", cf.Name, c.Name, err)
				continue
			}
			if strings.Contains(string(r.raw), contractPassword) || strings.Contains(string(r.raw), contractAPIKey) || strings.Contains(string(r.raw), oidcSecret) {
				failed++
				fmt.Printf("FAIL %s / %s: response contains a test secret\n", cf.Name, c.Name)
			}
			if why := cf.v2Only(c); why != "" && o.isV1() {
				w := want[c.Name]
				if w == nil {
					return 0, fmt.Errorf("%s: %q is an answer of v2 only (%s) and has no recording", cf.Name, c.Name, why)
				}
				if cf.V2Only == "" && len(diffResults(w, c.withoutForms(w, r, false))) == 0 {
					failed++
					fmt.Printf("FAIL %s / %s: v1 answers the same, v2_only is wrong\n", cf.Name, c.Name)
				}
				results = append(results, w)
				continue
			}
			if c.Status != 0 && r.Status != c.Status && o.Agent == "" {
				failed++
				fmt.Printf("FAIL %s / %s: expected status %d, got %d %s\n", cf.Name, c.Name, c.Status, r.Status, clip(string(r.raw)))
			}
			results = append(results, r)
			if !record {
				w, ok := want[c.Name]
				if ok && o.isGo() {
					var found []string
					found, r = c.V2.check(w, r)
					if found = append(checkPolicy(r), found...); len(found) > 0 {
						failed++
						fmt.Printf("FAIL %s / %s %s %s\n  %s\n", cf.Name, c.Name, c.Method, c.Path, strings.Join(found, "\n  "))
					}
				}
				if !ok {
					failed++
					fmt.Printf("FAIL %s / %s: not recorded, run record first\n", cf.Name, c.Name)
				} else if d := diffResults(w, c.withoutForms(w, c.withoutDifferences(w, r), !o.isV1())); len(d) > 0 && !c.otherStatus(r) {
					failed++
					fmt.Printf("FAIL %s / %s %s %s\n  %s\n", cf.Name, c.Name, c.Method, c.Path, strings.Join(d, "\n  "))
				}
			}
			if o.SpecMode != "off" && r.Type == "application/json" && len(r.raw) > 0 {
				var raw any
				if json.Unmarshal(r.raw, &raw) == nil {
					for _, issue := range spec.Issues(r, raw) {
						specIssues++
						fmt.Printf("SPEC %s / %s %s %s: %s\n", cf.Name, c.Name, c.Method, c.Path, issue.Msg)
						report = append(report, reported{File: cf.Name, Case: c.Name, Issue: issue})
					}
				}
			}
		}
		env.Close(o.Keep)
		if o.Keep {
			fmt.Printf("kept %s\n", env.Dir)
		}
		if record {
			if err := writeRecorded(recordedPath(o, cf.Name), results); err != nil {
				return 0, err
			}
		}
	}
	if o.Report != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return 0, err
		}
		if err := os.WriteFile(o.Report, data, 0o644); err != nil {
			return 0, err
		}
	}
	uncovered, err := coverage(o, files)
	if err != nil {
		return 0, err
	}
	if calls := stub.ExternalCalls(); len(calls) > 0 {
		fmt.Printf("outbound calls answered by the stub: %s\n", strings.Join(calls, ", "))
	}
	mode := "check"
	if record {
		mode = "record"
	}
	fmt.Printf("%s: %d cases, %d failed, %d openapi findings, %d routes without a case\n", mode, total, failed, specIssues, len(uncovered))
	if failed > 0 || (specIssues > 0 && o.SpecMode == "fail") || (o.Only == "" && len(uncovered) > 0) {
		return 1, nil
	}
	return 0, nil
}

func statusOf(r *Result) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("status %d %s", r.Status, clip(string(r.raw)))
}

func readRecorded(path string) (map[string]*Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w (run record first)", err)
	}
	var list []*Result
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]*Result{}
	for _, r := range list {
		out[r.Name] = r
	}
	return out, nil
}

func writeRecorded(path string, results []*Result) error {
	data, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

type routeRule struct {
	method string
	rule   string
	re     *regexp.Regexp
	params int
}

var flaskParam = regexp.MustCompile(`<(?:([a-z]+):)?[A-Za-z_]+>`)

func loadRoutes(path string) ([]*routeRule, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []*routeRule
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) != 2 {
			continue
		}
		var b strings.Builder
		last := 0
		n := 0
		for _, m := range flaskParam.FindAllStringSubmatchIndex(parts[1], -1) {
			b.WriteString(regexp.QuoteMeta(parts[1][last:m[0]]))
			if m[2] >= 0 && parts[1][m[2]:m[3]] == "path" {
				b.WriteString(`.+`)
			} else {
				b.WriteString(`[^/]+`)
			}
			last = m[1]
			n++
		}
		b.WriteString(regexp.QuoteMeta(parts[1][last:]))
		out = append(out, &routeRule{method: parts[0], rule: parts[1], re: regexp.MustCompile("^" + b.String() + "$"), params: n})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].params < out[j].params })
	return out, sc.Err()
}

func coverage(o *Options, files []*CaseFile) ([]string, error) {
	rules, err := loadRoutes(filepath.Join(o.Contract, "routes.txt"))
	if err != nil {
		return nil, err
	}
	hit := map[string]bool{}
	for _, cf := range files {
		for _, c := range append(append([]Case{}, cf.Setup...), cf.Cases...) {
			p := c.Path
			if i := strings.IndexByte(p, '?'); i >= 0 {
				p = p[:i]
			}
			matched := false
			for _, r := range rules {
				if r.method != strings.ToUpper(c.Method) {
					continue
				}
				if (c.Route != "" && c.Route == r.rule) || (c.Route == "" && r.re.MatchString(p)) {
					hit[r.method+" "+r.rule] = true
					matched = true
					break
				}
			}
			if !matched && !strings.HasPrefix(c.Name, "unknown") {
				fmt.Printf("NOTE %s / %s: %s %s matches no route\n", cf.Name, c.Name, c.Method, c.Path)
			}
		}
	}
	var missing []string
	for _, r := range rules {
		k := r.method + " " + r.rule
		if !hit[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	if o.Only == "" {
		for _, m := range missing {
			fmt.Printf("UNCOVERED %s\n", m)
		}
	}
	return missing, nil
}

func coverageOnly(o *Options) (int, error) {
	files, err := loadCaseFiles(filepath.Join(o.Contract, "cases"), o.Only)
	if err != nil {
		return 0, err
	}
	missing, err := coverage(o, files)
	if err != nil {
		return 0, err
	}
	rules, _ := loadRoutes(filepath.Join(o.Contract, "routes.txt"))
	fmt.Printf("coverage: %d of %d method routes have a case\n", len(rules)-len(missing), len(rules))
	if len(missing) > 0 {
		return 1, nil
	}
	return 0, nil
}
