package yamlperf

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/configpaths"
	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/monitorpaths"
	"github.com/chr0nzz/traefik-manager/internal/mwtemplates"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/pypath"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/staticedit"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
	"go.yaml.in/yaml/v3"
)

const (
	baseItems = 1500
	growth    = 4
	maxRatio  = 6.0
	cpuFloor  = 5 * time.Millisecond

	cpuRetries = 2
)

func items(n int, f func(i int) string, sep string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = f(i)
	}
	return strings.Join(parts, sep)
}

func lines(n int, f func(i int) string) string {
	var b strings.Builder
	for i := range n {
		b.WriteString(f(i))
		b.WriteString("\n")
	}
	return b.String()
}

func indented(src string) string {
	var b strings.Builder
	for line := range strings.Lines(src) {
		b.WriteString("        " + line)
	}
	return b.String()
}

func nest(depth int, inner string) string {
	return strings.Repeat("[", depth) + inner + strings.Repeat("]", depth)
}

func oddRoutes(n int) string {
	return "http:\n  routers:\n" + lines(n, func(i int) string {
		return fmt.Sprintf("    r%d:\n      # c%d\n      rule: Host(`r%d.test`)\n      service: [s%d]\n      priority: 2026-01-0%d", i, i, i, i, 1+i%9)
	}) + "  middlewares:\n" + lines(n, func(i int) string {
		return fmt.Sprintf("    m%d:  # key\n      # first\n      headers:  # c\n        X-A: \"{{ .A%d }}\"", i, i)
	})
}

type shape struct {
	name string
	gen  func(n int) string
}

var shapes = []shape{
	{"list-short", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("a%d", i) }, ", ") + "]\n"
	}},
	{"list-short-nospace", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("a%d", i) }, ",") + "]\n"
	}},
	{"list-multibyte", func(n int) string {
		return "\u00e9: [" + items(n, func(i int) string { return fmt.Sprintf("\u00e9\u2603%d", i) }, ", ") + "]\n"
	}},
	{"list-nested", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("[a%d, {k: \u00e9%d}]", i, i) }, ",") + "]\n"
	}},
	{"list-quoted", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("\"a%d\", 'b%d'", i, i) }, ",") + "]  # end\n"
	}},
	{"anchors-nospace", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("&a%d", i) }, ",") + "]\n"
	}},
	{"anchors-multibyte-line", func(n int) string {
		return "\u00e9: [" + items(n, func(i int) string { return fmt.Sprintf("&a%d", i) }, ",") + "]\n"
	}},
	{"anchors-then-blanks", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("&a%d", i) }, ",") + "," + strings.Repeat(" ", n) + "b]\n"
	}},
	{"flow-map-anchors", func(n int) string {
		return "x: {" + items(n, func(i int) string { return fmt.Sprintf("k%d: &a%d", i, i) }, ",") + "}\n"
	}},
	{"flow-map-anchored-values", func(n int) string {
		return "x: {" + items(n, func(i int) string { return fmt.Sprintf("k%d: &a%d v", i, i) }, ", ") + "}\n"
	}},
	{"aliases", func(n int) string {
		return "a: &a {k: v}\nx: [" + items(n, func(int) string { return "*a" }, ", ") + "]\n"
	}},
	{"anchor-alias-pairs", func(n int) string {
		return lines(n, func(i int) string { return fmt.Sprintf("k%d: &a%d v%d\nr%d: *a%d", i, i, i, i, i) })
	}},
	{"wide-routes", func(n int) string { return "t: !x y\n" + oddRoutes(n) }},
	{"wide-template-keys", func(n int) string {
		return "http:\n  middlewares:\n" + lines(n, func(i int) string {
			return fmt.Sprintf("    '{{ env \"M%d\" }}':  # key\n      # first\n      headers: {a: '{{ .V%d }}'}", i, i)
		})
	}},
	{"wide-merges", func(n int) string {
		return "b: &b {k: 1, l: 2}\nhttp:\n  middlewares:\n" + lines(n, func(i int) string {
			return fmt.Sprintf("    m%d:\n      <<: *b\n      d: 2026-01-02\n      f: .inf", i)
		})
	}},
	{"wide-twice", func(n int) string {
		return "t: !x y\nhttp:\n  middlewares:\n" + lines(n, func(i int) string { return fmt.Sprintf("    m%d: {a: 1, a: 2}", i%7) })
	}},
	{"wide-broken-at-the-end", func(n int) string { return oddRoutes(n) + "x: [\n" }},
	{"wide-middleware-comments", func(n int) string {
		return "http:\n  middlewares:\n    m:\n      # first\n      headers:\n" + lines(n, func(i int) string { return fmt.Sprintf("        h%d: v  # c%d\n# out", i, i) })
	}},
	{"tags-one-line", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("!!str a%d", i) }, ", ") + "]\n"
	}},
	{"tags-after-anchors", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("&a%d !!str v", i) }, ",") + "]\n"
	}},
	{"static-entry-points", func(n int) string {
		return "entryPoints:\n" + lines(n, func(i int) string {
			return fmt.Sprintf("  e%d:  # note %d\n    address: ':%d'\n    http3: {}\n  u%d: {address: ':%d/udp'}", i, i, 1000+i, i, 9000+i)
		})
	}},
	{"static-plugins", func(n int) string {
		return "experimental:\n  plugins:\n" + lines(n, func(i int) string { return fmt.Sprintf("    p%d: {moduleName: m%d, version: v1}", i, i) })
	}},
	{"static-trusted-ips", func(n int) string {
		return "entryPoints:\n  e0:\n    forwardedHeaders:\n      trustedIPs:\n" + lines(n, func(i int) string { return fmt.Sprintf("      - 10.%d.%d.1/32  # c", i/250, i%250) })
	}},
	{"static-long-text", func(n int) string {
		return "a: \"" + items(n, func(i int) string { return fmt.Sprintf("w%d\\t'x  y", i) }, " ") + "\"\nb: " + items(n, func(i int) string { return fmt.Sprintf("w%d", i) }, " ") + "\n"
	}},
	{"templates-values", func(n int) string {
		return "x: [" + items(n, func(i int) string { return fmt.Sprintf("\"{{ .A%d }}\"", i) }, ", ") + "]\n"
	}},
	{"templates-plain", func(n int) string {
		return lines(n, func(i int) string { return fmt.Sprintf("k%d: Host(`{{ .A%d }}`) {{.B}}", i, i) })
	}},
	{"templates-keys", func(n int) string {
		return lines(n, func(i int) string { return fmt.Sprintf("\"k{{ .A%d }}\": v", i) })
	}},
	{"templates-one-scalar", func(n int) string {
		return "x: '" + items(n, func(i int) string { return fmt.Sprintf("{{ .A%d }}", i) }, " ") + "'\n"
	}},
	{"templates-overlapping", func(n int) string {
		return "x: '" + items(n, func(i int) string { return "{{.A}}TM_TEMPLATE_0__" }, "") + "'\n"
	}},
	{"single-quoted-long", func(n int) string {
		return "x: '" + items(n, func(i int) string { return fmt.Sprintf("w%d ''q''", i) }, " ") + "'\n"
	}},
	{"double-quoted-long", func(n int) string {
		return "x: \"" + items(n, func(i int) string { return fmt.Sprintf("w%d \\u00e9 \\\" \\\\", i) }, " ") + "\"\n"
	}},
	{"double-quoted-multiline", func(n int) string {
		return "x: \"" + items(n, func(i int) string { return fmt.Sprintf("w%d", i) }, "\n  ") + "\"\n"
	}},
	{"literal", func(n int) string {
		return "x: |\n" + lines(n, func(i int) string { return fmt.Sprintf("  line %d \u00e9", i) })
	}},
	{"folded", func(n int) string { return "x: >\n" + lines(n, func(i int) string { return fmt.Sprintf("  w%d", i) }) }},
	{"plain-multiline", func(n int) string { return "x: w\n" + lines(n, func(i int) string { return fmt.Sprintf("  w%d", i) }) }},
	{"comments", func(n int) string {
		return lines(n, func(i int) string { return fmt.Sprintf("# c%d\nk%d: v # t%d", i, i, i) })
	}},
	{"comments-in-flow", func(n int) string {
		return "x: [\n" + lines(n, func(i int) string { return fmt.Sprintf("  a%d, # c%d", i, i) }) + "]\n"
	}},
	{"long-prefix-keys", func(n int) string {
		p := strings.Repeat("k", 64)
		return lines(n, func(i int) string { return fmt.Sprintf("%s%d: v", p, i) })
	}},
	{"composites", func(n int) string {
		return "http:\n  services:\n    s0: {loadBalancer: {servers: [{url: 'http://a'}]}}\n" + lines(n/3+1, func(i int) string {
			return fmt.Sprintf("    c%d: {weighted: {services: [{name: s0}, {name: c%d}]}}", i, i+1)
		}) + "  routers:\n" + lines(n/3+1, func(i int) string { return fmt.Sprintf("    \"r{{ .A%d }}\": {rule: x, service: s0}", i) })
	}},
	{"tls-options", func(n int) string {
		return "tls:\n  options:\n" + lines(n/2+1, func(i int) string {
			return fmt.Sprintf("    o%d:  # c%d\n      minVersion: VersionTLS12  # d", i, i)
		}) + "http:\n  routers:\n" + lines(n/3+1, func(i int) string { return fmt.Sprintf("    r%d: {rule: x, service: s, tls: {options: o0}}", i) })
	}},
	{"deep-flow", func(n int) string {
		return "x: [" + items(n/20+1, func(i int) string { return nest(95, fmt.Sprintf("a%d", i)) }, ",") + "]\n"
	}},
	{"deep-block", func(n int) string {
		var b strings.Builder
		for i := range n/50 + 1 {
			fmt.Fprintf(&b, "k%d:\n", i)
			for d := 1; d < 95; d++ {
				fmt.Fprintf(&b, "%sk:\n", strings.Repeat(" ", d))
			}
			fmt.Fprintf(&b, "%sv\n", strings.Repeat(" ", 95))
		}
		return b.String()
	}},
	{"crlf-tabs", func(n int) string {
		return items(n, func(i int) string { return fmt.Sprintf("k%d: a\tb", i) }, "\r\n") + "\r\n"
	}},
	{"bom-cr", func(n int) string {
		return "\ufeff" + items(n, func(i int) string { return fmt.Sprintf("k%d: v", i) }, "\r") + "\r"
	}},
	{"cert-resolvers", func(n int) string {
		return "certificatesResolvers:\n" + lines(n, func(i int) string { return fmt.Sprintf("  r%d: {acme: {email: a@b.c}}", i) })
	}},
	{"routers", func(n int) string {
		return "http:\n  routers:\n" + lines(n/4+1, func(i int) string {
			return fmt.Sprintf("    r%d: {rule: \"Host(`r%d`)\", service: s%d, middlewares: [m%d]}", i, i, i, i)
		}) + "  services:\n" + lines(n/4+1, func(i int) string {
			return fmt.Sprintf("    s%d:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:%d", i, i)
		}) + "  middlewares:\n" + lines(n/4+1, func(i int) string {
			return fmt.Sprintf("    m%d:\n      headers:\n        frameDeny: true\n", i)
		})
	}},
	{"routers-commented", func(n int) string {
		return "x: &d {entryPoints: [web]}\nhttp:\n  routers:\n" + lines(n/4, func(i int) string {
			return fmt.Sprintf("    # head %d\n    r%d: # eol\n      <<: *d\n      # inside\n      rule: Host(`r%d`)\n      service: s0\n", i, i, i)
		}) + "  services:\n    s0: {loadBalancer: {servers: []}}\n"
	}},
	{"routers-anchored", func(n int) string {
		return "http:\n  routers:\n    r0: {rule: a, service: s0, x: [" + items(n/2, func(i int) string { return fmt.Sprintf("&a%d v", i) }, ", ") + "]}\n    r1: {rule: a, service: s0, x: [" +
			items(n/2, func(i int) string { return fmt.Sprintf("*a%d", i) }, ", ") + "]}\n"
	}},
	{"huge-middleware", func(n int) string {
		return "http:\n  middlewares:\n    m:\n      headers:\n        customRequestHeaders:\n" +
			lines(n, func(i int) string { return fmt.Sprintf("          h%d: \"v%d \u00e9\"  # c", i, i) }) +
			"  routers:\n    r: {rule: \"Host(`a`)\", service: s, middlewares: [m]}\n"
	}},
	{"huge-flow-middleware", func(n int) string {
		return "http:\n  middlewares:\n    m: {headers: {customRequestHeaders: {" +
			items(n, func(i int) string { return fmt.Sprintf("h%d: v%d", i, i) }, ", ") + "}}}\n"
	}},
	{"alias-to-template", func(n int) string {
		var b strings.Builder
		b.WriteString("a: &a '__TM_TEMPLATE_0__'\n")
		for i := range 14 {
			fmt.Fprintf(&b, "t%d: '{{ __TM_TEMPLATE_%d__ __TM_TEMPLATE_%d__ }}'\n", i, i+1, i+1)
		}
		return b.String() + "end: '{{ x }}'\nx: [" + items(n, func(int) string { return "*a" }, ", ") + "]\n"
	}},
	{"repeated-literal-placeholder", func(n int) string {
		return "t: '{{ " + strings.Repeat("v", 64<<10) + " }}'\nx: '" + items(n, func(int) string { return "__TM_TEMPLATE_0__" }, " ") + "'\n"
	}},
	{"nested-chain", func(n int) string {
		var b strings.Builder
		for i := range 22 {
			fmt.Fprintf(&b, "t%d: '{{ __TM_TEMPLATE_%d__ __TM_TEMPLATE_%d__ }}'\n", i, i+1, i+1)
		}
		b.WriteString("end: '{{ x }}'\n")
		return b.String() + lines(n, func(i int) string { return fmt.Sprintf("k%d: v%d", i, i) })
	}},
	{"settings-domains", func(n int) string {
		return "auth_enabled: false\ndomains: [" + items(n, func(i int) string { return fmt.Sprintf("d%d.example.com", i) }, ", ") + "]\n"
	}},
}

type entry struct {
	name string
	prep func(t *testing.T, src string) (func(), bool)
}

func agentLoad(src string) routes.AgentLoad {
	return func() (*routes.AgentConfigs, bool) {
		f, err := routes.LoadAgentFile(context.Background(), routes.NewBudget(), "f.yml", src)
		return &routes.AgentConfigs{Files: []routes.AgentFile{f}}, err == nil
	}
}

func tempFile(t *testing.T, src string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f.yml")
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func noEnv(string) (string, bool) { return "", false }

func rawEnv(t *testing.T, path string) *routes.RawEnv {
	return &routes.RawEnv{Paths: []string{path}, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "backups"), T: i18n.Null}
}

func buildInput(files []*routes.Parsed) *routes.Input {
	return &routes.Input{Files: files, DisabledRoutes: routes.NewDict(), Ledger: routes.NewDict(),
		EntryPointMW: func() *routes.Dict { return routes.NewDict() }, Fetch: func(string) (any, error) { return nil, nil }, LiveTLS: true}
}

var entries = []entry{
	{"settings.UnusualYAML", func(t *testing.T, src string) (func(), bool) {
		var doc yaml.Node
		if yaml.Unmarshal([]byte(src), &doc) != nil {
			return nil, false
		}
		return func() { settings.UnusualYAML(src, &doc) }, true
	}},
	{"settings.Document", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = settings.Document([]byte(src)) }, true
	}},
	{"settings.ParseYAML", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = settings.ParseYAML([]byte(src)) }, true
	}},
	{"settings.Store.Load", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { (&settings.Store{Path: p, Env: noEnv}).Load() }, true
	}},
	{"gate.SettingsFile.Load", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { (&gate.SettingsFile{Path: p, Getenv: func(string) string { return "" }}).Load() }, true
	}},
	{"routes.ReadFileContext", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { _, _ = routes.ReadFileContext(context.Background(), nil, p) }, true
	}},
	{"monitorpaths.Problem", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		lookup := func(k string) (string, bool) { return map[string]string{"CONFIG_PATHS": p}[k], k == "CONFIG_PATHS" }
		return func() {
			paths := &settings.Paths{Store: &settings.Store{Path: filepath.Join(filepath.Dir(p), "manager.yml"), Env: lookup}, AppDir: "/app"}
			monitorpaths.New(paths, lookup)
			paths.Problem("log", "/nope/access.log", nil)
		}, true
	}},
	{"routes.Build", func(t *testing.T, src string) (func(), bool) {
		p, err := routes.ParseText("f.yml", src)
		if err != nil {
			return nil, false
		}
		return func() { _, _, _ = routes.Build(buildInput([]*routes.Parsed{p})) }, true
	}},
	{"routes.EntryPointMiddlewares", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { _, _ = routes.EntryPointMiddlewares(p) }, true
	}},
	{"routes.StaticPlugins", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, "experimental:\n  plugins:\n    p:\n      settings:\n"+indented(src))
		return func() { _, _ = routes.StaticPlugins(p) }, true
	}},
	{"mwtemplates.List", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, "templates:\n- id: a\n  name: b\n  yaml:\n"+indented(src))
		return func() { (mwtemplates.Store{Path: p}).List() }, true
	}},
	{"routes.CertResolvers", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { _, _ = routes.CertResolvers(p) }, true
	}},
	{"routes.RawGet", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := rawEnv(t, p)
		return func() { _ = routes.RawGet(env, "f.yml::r0") }, true
	}},
	{"routes.RawSave.file", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := rawEnv(t, p)
		in := routes.RawSaveInput{Content: "http:\n  routers:\n    r0: {rule: Host(`x`), service: s0}\n  middlewares:\n    m0: {headers: {frameDeny: true}}\n"}
		return func() { _ = routes.RawSave(env, "f.yml::r0", in) }, true
	}},
	{"routes.RawSave.content", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, "http:\n  routers:\n    r0: {rule: Host(`x`), service: s0}\n  services:\n    s0: {loadBalancer: {servers: []}}\n")
		env := rawEnv(t, p)
		return func() { _ = routes.RawSave(env, "f.yml::r0", routes.RawSaveInput{Content: src}) }, true
	}},
	{"routes.Toggle.off", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		return func() { _, _ = routes.Toggle(env, "r0", false) }, true
	}},
	{"routes.Toggle.on", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		snap := yamlrt.Map{{Key: "r0", Value: yamlrt.Map{{Key: "protocol", Value: "http"},
			{Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "Host(`x`)"}, {Key: "service", Value: "s0"}}},
			{Key: "service", Value: yamlrt.Map{{Key: "loadBalancer", Value: yamlrt.Map{}}}}, {Key: "configFile", Value: "f.yml"}}}}
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: snap, Ledger: yamlrt.Map{}}
		return func() { _, _ = routes.Toggle(env, "r0", true) }, true
	}},
	{"routes.Delete", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{{Key: "tp::s0-transport", Value: yamlrt.Map{}}}}
		return func() { _, _ = routes.Delete(env, routes.DeleteInput{RouterID: "r0"}) }, true
	}},
	{"routes.Save.edit", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		in := routes.SaveInput{Form: saveForm("r0", true), Settings: saveSettings}
		return func() { _, _ = routes.Save(env, in) }, true
	}},
	{"routes.Save.new", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		in := routes.SaveInput{Form: saveForm("fresh", false), Settings: saveSettings}
		return func() { _, _ = routes.Save(env, in) }, true
	}},
	{"routes.AgentToggle", func(t *testing.T, src string) (func(), bool) {
		env := &routes.EditEnv{Raw: rawEnv(t, tempFile(t, "")), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		load := agentLoad(src)
		return func() { _, _ = routes.AgentToggle(env, load, "a1", "r0", false) }, true
	}},
	{"routes.AgentDelete", func(t *testing.T, src string) (func(), bool) {
		env := &routes.EditEnv{Raw: rawEnv(t, tempFile(t, "")), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		load := agentLoad(src)
		return func() { _, _ = routes.AgentDelete(env, load, "a1", routes.DeleteInput{RouterID: "r0"}) }, true
	}},
	{"routes.AgentToggle.on", func(t *testing.T, src string) (func(), bool) {
		snap := yamlrt.Map{{Key: "agent_a1::r9", Value: yamlrt.Map{{Key: "protocol", Value: "http"},
			{Key: "router", Value: yamlrt.Map{{Key: "rule", Value: "Host(`{{ x }}`)"}, {Key: "service", Value: "s9"}}},
			{Key: "service", Value: yamlrt.Map{{Key: "loadBalancer", Value: yamlrt.Map{}}}}, {Key: "configFile", Value: "f.yml"}}}}
		env := &routes.EditEnv{Raw: rawEnv(t, tempFile(t, "")), Disabled: snap, Ledger: yamlrt.Map{}}
		return func() { _, _ = routes.AgentToggle(env, agentLoad(src), "a1", "r9", true) }, true
	}},
	{"routes.AgentSave", func(t *testing.T, src string) (func(), bool) {
		env := &routes.EditEnv{Raw: rawEnv(t, tempFile(t, "")), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		form := saveForm("r0", true)
		form.Set("agent_id", "a1")
		form.Set("configFile", "f.yml")
		in := routes.SaveInput{Form: form, Settings: saveSettings, Agent: &routes.SaveAgent{ID: "a1", Load: agentLoad(src)}}
		return func() { _, _ = routes.Save(env, in) }, true
	}},
	{"routes.MiddlewareSave.rename", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		in := routes.MiddlewareSaveInput{Form: url.Values{"middlewareName": {"fresh"}, "middlewareContent": {"compress: {}"}, "isMwEdit": {"true"}, "originalMwId": {"m0"}}}
		return func() { _, _ = routes.MiddlewareSave(env, in) }, true
	}},
	{"routes.MiddlewareSave.content", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, "http: {}\n")
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		in := routes.MiddlewareSaveInput{Form: url.Values{"middlewareName": {"fresh"}, "middlewareContent": {src}}}
		return func() { _, _ = routes.MiddlewareSave(env, in) }, true
	}},
	{"routes.MiddlewareDelete", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		env := &routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		return func() { _, _ = routes.MiddlewareDelete(env, routes.MiddlewareDeleteInput{Name: "m0", Force: true}) }, true
	}},
	{"routes.AgentMiddlewareSave", func(t *testing.T, src string) (func(), bool) {
		env := &routes.EditEnv{Raw: rawEnv(t, tempFile(t, "")), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}
		in := routes.MiddlewareSaveInput{Form: url.Values{"middlewareName": {"fresh"}, "middlewareContent": {"compress: {}"}, "configFile": {"f.yml"}, "isMwEdit": {"true"}, "originalMwId": {"m0"}},
			Agent: &routes.SaveAgent{ID: "a1", Load: agentLoad(src)}}
		return func() { _, _ = routes.MiddlewareSave(env, in) }, true
	}},
	{"routes.ServiceSave.rename", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		in := routes.ServiceSaveInput{Body: `{"name": "fresh", "originalName": "s0", "type": "loadBalancer", "children": [{"address": "a:1"}]}`}
		return func() {
			_, _ = routes.ServiceSave(&routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, in)
		}, true
	}},
	{"routes.ServiceDelete", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() {
			_, _ = routes.ServiceDelete(&routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, routes.ServiceInput{Name: "s0", Force: true})
		}, true
	}},
	{"routes.AgentServiceSave", func(t *testing.T, src string) (func(), bool) {
		in := routes.ServiceSaveInput{Body: `{"name": "s0", "originalName": "s0", "type": "weighted", "children": [{"address": "a:1"}, {"address": "b:1"}]}`,
			Agent: &routes.SaveAgent{ID: "a1", Load: agentLoad(src)}}
		p := tempFile(t, "")
		return func() {
			_, _ = routes.ServiceSave(&routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, in)
		}, true
	}},
	{"routes.TLSOptionsList", func(t *testing.T, src string) (func(), bool) {
		p, err := routes.ParseText("f.yml", src)
		if err != nil {
			return nil, false
		}
		return func() { routes.TLSOptionsList([]*routes.Parsed{p}, func(string) string { return "" }) }, true
	}},
	{"routes.FindSelfRoute", func(t *testing.T, src string) (func(), bool) {
		p, err := routes.ParseText("f.yml", src)
		if err != nil {
			return nil, false
		}
		return func() { routes.FindSelfRoute([]*routes.Parsed{p}, "nobody.test") }, true
	}},
	{"routes.StaticPlugins", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() { routes.StaticPlugins(p) }, true
	}},
	{"staticedit.Shown", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = staticedit.Shown(staticedit.NewBudget(), src) }, true
	}},
	{"routes.TLSOptionSave.rename", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		in := routes.TLSOptionInput{Body: yamlrt.Map{{Key: "name", Value: "fresh"}, {Key: "originalName", Value: "o0"}, {Key: "sniStrict", Value: true}}}
		return func() {
			_, _ = routes.TLSOptionSave(&routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, in)
		}, true
	}},
	{"routes.TLSOptionDelete", func(t *testing.T, src string) (func(), bool) {
		p := tempFile(t, src)
		return func() {
			_, _ = routes.TLSOptionDelete(&routes.EditEnv{Raw: rawEnv(t, p), Disabled: yamlrt.Map{}, Ledger: yamlrt.Map{}}, routes.TLSOptionInput{Name: "o1"})
		}, true
	}},
	{"routes.BuildAgentList", func(t *testing.T, src string) (func(), bool) {
		return func() {
			budget := routes.NewBudget()
			f, err := routes.ParseAgentText(context.Background(), budget, "f.yml", src)
			if err != nil {
				return
			}
			_, _ = routes.BuildAgentList(&routes.AgentList{Files: []*routes.Parsed{f}, AgentID: "a1", Disabled: routes.NewDict(), Ledger: routes.NewDict(),
				Routers: routes.NewDict(), Services: routes.NewDict()})
		}, true
	}},
	{"ownfile.Parse", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = ownfile.Parse([]byte(src)) }, true
	}},
	{"ownfile.Parse.json", func(t *testing.T, src string) (func(), bool) {
		doc, err := ownfile.Parse([]byte(src))
		if err != nil {
			return nil, false
		}
		body, err := ownfile.Marshal(doc.Value)
		if err != nil {
			t.Fatal(err)
		}
		edited := append(append([]byte{}, body...), "later: 1\n"...)
		return func() {
			_, _ = ownfile.Parse(body)
			_, _ = ownfile.Parse(edited)
			_, _ = ownfile.Marshal(doc.Value)
		}, true
	}},
	{"yaml.CountNodes", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = yaml.CountNodes([]byte(src), 1<<30) }, true
	}},
	{"yamlrt.Parse", func(t *testing.T, src string) (func(), bool) {
		return func() { _, _ = yamlrt.Parse([]byte(src)) }, true
	}},
	{"yamlrt.Bytes", func(t *testing.T, src string) (func(), bool) {
		d, err := yamlrt.Parse([]byte(src))
		if err != nil {
			return nil, false
		}
		return func() { d.Bytes() }, true
	}},
	{"yamlrt.ParseStatic", func(t *testing.T, src string) (func(), bool) {
		return func() {
			if d, err := yamlrt.ParseStatic([]byte(src)); err == nil {
				d.Bytes()
			}
		}, true
	}},
	{"staticedit.Apply", func(t *testing.T, src string) (func(), bool) {
		return staticEdit(func(b *routes.Budget) error {
			_, err := staticedit.Apply(b, src, staticedit.Edit{Section: "entrypoints", Action: "edit", Name: "e0", OldName: "e0",
				Data: yamlrt.Map{{Key: "address", Value: ":443"}, {Key: "http3", Value: true}}})
			return err
		})
	}},
	{"staticedit.TrustedIPs", func(t *testing.T, src string) (func(), bool) {
		return staticEdit(func(b *routes.Budget) error {
			_, err := staticedit.TrustedIPs(b, src, staticedit.Preview{EntryPoint: "e0", Private: true})
			return err
		})
	}},
	{"staticedit.Check", func(t *testing.T, src string) (func(), bool) {
		return staticEdit(func(b *routes.Budget) error {
			_, err := staticedit.Check(b, src, "experimental: {}")
			return err
		})
	}},
	{"yamlrt.Patch.add", func(t *testing.T, src string) (func(), bool) {
		return patched(src, func(m yamlrt.Map) yamlrt.Map {
			return append(append(yamlrt.Map{}, m...), yamlrt.Item{Key: "zz", Value: yamlrt.Map{{Key: "a: b", Value: "{{ .c }}"}}})
		})
	}},
	{"yamlrt.Patch.everywhere", func(t *testing.T, src string) (func(), bool) {
		return patched(src, func(m yamlrt.Map) yamlrt.Map { return everyMap(m, 0).(yamlrt.Map) })
	}},
	{"yamlrt.Dump", func(t *testing.T, src string) (func(), bool) {
		d, err := yamlrt.Parse([]byte(src))
		if err != nil || d.Root == nil {
			return nil, false
		}
		return func() { d.Dump(d.Root) }, true
	}},
}

func patched(src string, edit func(yamlrt.Map) yamlrt.Map) (func(), bool) {
	const limit = 1 << 20
	run := func() bool {
		s, bad := yamlrt.ParseSource(src, yamlrt.NewTextHider(), nil)
		if bad != nil {
			return false
		}
		old, ok := s.Values(limit)
		if !ok {
			return false
		}
		_, _ = s.Patch(old, edit(old), yamlrt.PatchOptions{Sections: 2, Limit: limit})
		return true
	}
	return func() { run() }, run()
}

func everyMap(v any, depth int) any {
	switch x := v.(type) {
	case yamlrt.Map:
		out := make(yamlrt.Map, 0, len(x)+1)
		for _, it := range x {
			out = append(out, yamlrt.Item{Key: it.Key, Value: everyMap(it.Value, depth+1)})
		}
		return append(out, yamlrt.Item{Key: "zz", Value: "new"})
	case []any:
		if depth > 3 {
			return v
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = everyMap(e, depth+1)
		}
		return out
	}
	return v
}

func staticEdit(run func(b *routes.Budget) error) (func(), bool) {
	if errors.Is(run(staticedit.NewBudget()), staticedit.ErrUndecided) {
		return nil, false
	}
	return func() { run(staticedit.NewBudget()) }, true
}

type cost struct {
	cpu   time.Duration
	bytes uint64
	count uint64
}

func usedCPU() time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		panic(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

func measure(f func()) cost {
	runtime.GC()
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := usedCPU()
	f()
	cpu := usedCPU() - start
	runtime.ReadMemStats(&after)
	return cost{cpu, after.TotalAlloc - before.TotalAlloc, after.Mallocs - before.Mallocs}
}

func ratio(a, b float64) float64 {
	if a < 1 {
		a = 1
	}
	return b / a
}

func cpuProblem(small, big cost) string {
	if rt := ratio(float64(small.cpu), float64(big.cpu)); big.cpu >= cpuFloor && rt > maxRatio {
		return fmt.Sprintf("CPU time grew x%.1f for x%d input (%v -> %v)", rt, growth, small.cpu, big.cpu)
	}
	return ""
}

func allocProblems(small, big cost) []string {
	var out []string
	if rb := ratio(float64(small.bytes), float64(big.bytes)); big.bytes > 1<<20 && rb > maxRatio {
		out = append(out, fmt.Sprintf("allocated bytes grew x%.1f for x%d input", rb, growth))
	}
	if rc := ratio(float64(small.count), float64(big.count)); big.count > 10000 && rc > maxRatio {
		out = append(out, fmt.Sprintf("allocations grew x%.1f for x%d input", rc, growth))
	}
	return out
}

func leastCPU(fs, fb func(), small, big cost) string {
	slow := cpuProblem(small, big)
	for range cpuRetries {
		if slow == "" {
			return ""
		}
		small.cpu, big.cpu = min(small.cpu, measure(fs).cpu), min(big.cpu, measure(fb).cpu)
		slow = cpuProblem(small, big)
	}
	return slow
}

func problems(at func(scale int) func()) (found []string, big cost) {
	fs, fb := at(1), at(growth)
	small, big := measure(fs), measure(fb)
	found = allocProblems(small, big)
	if slow := leastCPU(fs, fb, small, big); slow != "" {
		fl := at(growth * growth)
		if slow = leastCPU(fb, fl, measure(fb), measure(fl)); slow != "" {
			found = append(found, slow)
		}
	}
	return found, big
}

const (
	allocPerInputByte = 400
	allocFloor        = 160 << 20
)

func boundProblem(c cost, input int) string {
	if limit := uint64(allocPerInputByte*input + allocFloor); c.bytes > limit {
		return fmt.Sprintf("allocated %d MB for %d input bytes (limit %d MB)", c.bytes>>20, input, limit>>20)
	}
	return ""
}

func check(t *testing.T, at func(scale int) func()) cost {
	t.Helper()
	found, big := problems(at)
	for _, p := range found {
		t.Error(p)
	}
	return big
}

func scaled(t *testing.T, s shape, e entry) (at func(scale int) func(), ok bool) {
	fns := map[int]func(){}
	for _, scale := range []int{1, growth} {
		f, ok := e.prep(t, s.gen(scale*baseItems))
		if !ok {
			return nil, false
		}
		fns[scale] = f
	}
	return func(scale int) func() {
		if f, ok := fns[scale]; ok {
			return f
		}
		f, ok := e.prep(t, s.gen(scale*baseItems))
		if !ok {
			t.Fatal("entry point refused the larger input")
		}
		return f
	}, true
}

func TestEntryPointsScaleLinearly(t *testing.T) {
	accepted := map[string]int{}
	for _, s := range shapes {
		for _, e := range entries {
			t.Run(s.name+"/"+e.name, func(t *testing.T) {
				at, ok := scaled(t, s, e)
				if !ok {
					t.Skip("entry point does not accept this shape")
				}
				if accepted[e.name]++; accepted[e.name] == 1 {
					at(1)()
				}
				big := check(t, at)
				if p := boundProblem(big, len(s.gen(growth*baseItems))); p != "" {
					t.Error(p)
				}
			})
		}
	}
	if t.Failed() {
		return
	}
	for _, e := range entries {
		if accepted[e.name] == 0 {
			t.Errorf("%s accepts no shape, so nothing is measured", e.name)
		}
	}
}

var planted = map[string]struct {
	seen string
	work func(small cost, times float64)
}{
	"work without memory": {"CPU time", func(small cost, times float64) {
		end := usedCPU() + time.Duration(times*float64(max(small.cpu, time.Millisecond)))
		for usedCPU() < end {
			for i := range 20000 {
				plantSink += i
			}
		}
	}},
	"copies": {"allocated bytes", func(small cost, times float64) {
		for left := times * float64(max(small.bytes, 256<<10)); left > 0; left -= 4096 {
			plantPiece = make([]byte, 4096)
		}
	}},
	"many small pieces": {"allocations", func(small cost, times float64) {
		for range int(times * float64(max(small.count, 3000))) {
			plantPiece = make([]byte, 8)
		}
	}},
}

const plantedItems = baseItems / 10

var (
	plantSink  int
	plantPiece []byte
)

func TestAQuadraticPathInAnyReaderIsFound(t *testing.T) {
	for _, e := range entries {
		at := slices.IndexFunc(shapes, func(s shape) bool { _, ok := e.prep(t, s.gen(plantedItems)); return ok && s.name == "routers" })
		if at < 0 {
			at = slices.IndexFunc(shapes, func(s shape) bool { _, ok := e.prep(t, s.gen(plantedItems)); return ok })
		}
		if at < 0 {
			t.Fatalf("%s accepts no shape", e.name)
		}
		prepared := func(scale int) func() {
			f, ok := e.prep(t, shapes[at].gen(scale*plantedItems))
			if !ok {
				t.Fatalf("%s refuses the larger input", e.name)
			}
			return f
		}
		prepared(1)()
		small := measure(prepared(1))
		for name, plant := range planted {
			t.Run(e.name+"/"+name, func(t *testing.T) {
				found, _ := problems(func(scale int) func() {
					f := prepared(scale)
					return func() { f(); plant.work(small, float64(scale*scale)) }
				})
				if !strings.Contains(strings.Join(found, ", "), plant.seen) {
					t.Errorf("not found in %s: %q", shapes[at].name, found)
				}
			})
		}
	}
}

func configDir(t *testing.T, n int) (configpaths.Env, []string) {
	t.Helper()
	dir := t.TempDir()
	for i := range n {
		src := fmt.Sprintf("http:\n  routers:\n    r%d: {rule: \"Host(`r%d`)\", service: s%d}\n  services:\n    s%d: {loadBalancer: {servers: [{url: \"http://a:%d\"}]}}\n", i, i, i, i, i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%05d.yml", i)), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := configpaths.Env{Lookup: func(k string) (string, bool) {
		if k == "CONFIG_DIR" {
			return dir, true
		}
		return "", false
	}, AppDir: t.TempDir(), Cache: &configpaths.ScanCache{}}
	list, ok := configpaths.Current(env)
	if !ok || len(list.Paths) != n {
		t.Fatalf("listed %d of %d files", len(list.Paths), n)
	}
	return env, list.Paths
}

func TestManySmallFilesScaleLinearly(t *testing.T) {
	n := baseItems / 10
	run := func(env configpaths.Env) func() {
		return func() {
			env.Cache = &configpaths.ScanCache{}
			list, ok := configpaths.Current(env)
			if !ok {
				t.Fatal("list failed")
			}
			files := make([]*routes.Parsed, 0, len(list.Paths))
			for _, p := range list.Paths {
				f, err := routes.ReadFileContext(context.Background(), nil, p)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, f)
			}
			in := buildInput(files)
			in.DirSet = true
			if _, why, err := routes.Build(in); err != nil {
				t.Fatalf("%s %v", why, err)
			}
		}
	}
	check(t, func(scale int) func() {
		env, _ := configDir(t, scale*n)
		return run(env)
	})
}

func TestRawCrossFileChecksScaleLinearly(t *testing.T) {
	n := baseItems / 4
	at := func(scale int) func() {
		dir := t.TempDir()
		k := scale * n
		target := filepath.Join(dir, "dynamic.yml")
		other := filepath.Join(dir, "b.yml")
		os.WriteFile(target, []byte("http:\n  routers:\n    web: {rule: Host(`w`), service: s}\n  services:\n    s: {loadBalancer: {servers: []}}\n"), 0o600)
		os.WriteFile(other, []byte("http:\n  routers:\n"+lines(k, func(i int) string {
			return fmt.Sprintf("    o%d: {rule: Host(`o%d`), service: s, middlewares: [m%d, c%d]}", i, i, i, i)
		})+"  middlewares:\n"+lines(k, func(i int) string {
			return fmt.Sprintf("    m%d: {headers: {frameDeny: true}}\n    c%d: {headers: {frameDeny: false}}", i, i)
		})), 0o600)
		content := "http:\n  routers:\n" + lines(k, func(i int) string {
			return fmt.Sprintf("    r%d: {rule: Host(`r%d`), service: s, middlewares: [m%d]}", i, i, i)
		}) + "  middlewares:\n" + lines(k, func(i int) string { return fmt.Sprintf("    c%d: {headers: {frameDeny: true}}", i) })
		env := &routes.RawEnv{Paths: []string{target, other}, Realpath: pypath.Realpath, BackupDir: filepath.Join(dir, "backups"), T: i18n.Null}
		return func() { _ = routes.RawSave(env, "dynamic.yml::web", routes.RawSaveInput{Content: content}) }
	}
	check(t, at)
}

func TestManyFilesStayInOneRequestBudget(t *testing.T) {
	shapes := map[string]string{
		"aliased-template": "a: &a '{{ " + strings.Repeat("v", 100<<10) + " }}'\nx: [" + strings.TrimSuffix(strings.Repeat("*a, ", 300), ", ") + "]\n",
		"aliased-mapping":  "a: &a {" + items(1000, func(i int) string { return fmt.Sprintf("k%d: v", i) }, ", ") + "}\nx: [" + strings.TrimSuffix(strings.Repeat("*a, ", 90), ", ") + "]\n",
		"large-plain":      "x: '" + strings.Repeat("v", 4<<20) + "'\n",
	}
	for name, src := range shapes {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for i := range 60 {
				os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.yml", i)), []byte(src), 0o600)
			}
			paths, _ := filepath.Glob(filepath.Join(dir, "*.yml"))
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			b := routes.NewBudget()
			var kept []*routes.Parsed
			refused := false
			for _, p := range paths {
				f, err := routes.ReadFileContext(context.Background(), b, p)
				if err != nil {
					t.Fatal(err)
				}
				refused = refused || f.Error != nil && *f.Error == routes.TooLarge
				kept = append(kept, f)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(kept)
			if !refused {
				t.Fatal("60 files read in one request")
			}
			if live := int64(after.HeapAlloc) - int64(before.HeapAlloc); live > 2*routes.RequestBudget {
				t.Fatalf("%d MB live after one request (limit %d MB)", live>>20, 2*routes.RequestBudget>>20)
			}
		})
	}
}

func TestToggleAcrossManyFilesScalesLinearly(t *testing.T) {
	n := baseItems / 10
	at := func(scale int) func() {
		_, paths := configDir(t, scale*n)
		dis := yamlrt.Map{}
		for i := range scale * n * 50 {
			dis = append(dis, yamlrt.Item{Key: fmt.Sprintf("x%d", i), Value: yamlrt.Map{{Key: "protocol", Value: "http"},
				{Key: "router", Value: yamlrt.Map{{Key: "service", Value: fmt.Sprintf("other%d", i)}}},
				{Key: "service", Value: yamlrt.Map{{Key: "loadBalancer", Value: yamlrt.Map{{Key: "serversTransport", Value: "t"}}}}}}})
		}
		raw := &routes.RawEnv{Paths: paths, Realpath: pypath.Realpath, BackupDir: filepath.Join(t.TempDir(), "b"), T: i18n.Null}
		return func() {
			env := &routes.EditEnv{Raw: raw, Disabled: dis, Ledger: yamlrt.Map{{Key: "tp::s0-transport", Value: yamlrt.Map{}}}}
			if _, err := routes.Toggle(env, "r0", false); err != nil {
				t.Fatal(err)
			}
			if _, err := routes.Delete(env, routes.DeleteInput{RouterID: "r1"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	check(t, at)
}

var saveSettings = yamlrt.Map{{Key: "domains", Value: []any{"example.com"}}, {Key: "cert_resolver", Value: "le"}}

func saveForm(name string, edit bool) url.Values {
	v := url.Values{"serviceName": {name}, "protocol": {"http"}, "targetIp": {"10.0.0.1"}, "targetPort": {"80"},
		"insecureSkipVerify": {"true"}, "headersPresetPresent": {"true"}, "headersPresetEnabled": {"true"}}
	if edit {
		v.Set("isEdit", "true")
		v.Set("originalId", name)
	}
	return v
}
