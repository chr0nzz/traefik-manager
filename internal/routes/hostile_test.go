package routes

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadFileStates(t *testing.T) {
	p, err := ReadFile(filepath.Join(t.TempDir(), "missing.yml"))
	if err != nil || p.Exists || p.ReadError {
		t.Fatalf("missing: %+v %v", p, err)
	}
	p, err = ReadFile(t.TempDir())
	if err != nil || !p.Exists || !p.ReadError {
		t.Fatalf("directory: %+v %v", p, err)
	}
	p, err = ReadFile(write(t, "bad.yml", []byte("http:\n  routers:\n    a: {rule: \xff}\n")))
	if err != nil || !p.ReadError || p.Display.Len() != 0 {
		t.Fatalf("not utf-8: %+v %v", p, err)
	}
	fifo := filepath.Join(t.TempDir(), "fifo.yml")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	done := make(chan *Parsed, 1)
	go func() { p, _ := ReadFile(fifo); done <- p }()
	select {
	case p := <-done:
		if p == nil || !p.Exists || !p.ReadError {
			t.Fatalf("fifo: %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a pipe blocks the read")
	}
}

func TestReadFileUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	path := write(t, "locked.yml", []byte("http: {}\n"))
	os.Chmod(path, 0o200)
	defer os.Chmod(path, 0o600)
	p, err := ReadFile(path)
	if err != nil || !p.ReadError {
		t.Fatalf("locked: %+v %v", p, err)
	}
}

func laughs(levels int) string {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	return b.String()
}

func TestHostileFilesShowWhatIsWrong(t *testing.T) {
	const route = "http: {routers: {a: {rule: x, service: s}}}\n"
	cases := []struct{ name, text, want string }{
		{"oversize", "x: '" + strings.Repeat("a", MaxFileBytes) + "'\n", TooLarge},
		{"oversize comments", strings.Repeat("# "+strings.Repeat("c", 98)+"\n", MaxFileBytes/100+10), TooLarge},
		{"deep", "x: " + strings.Repeat("[", 500) + strings.Repeat("]", 500) + "\n", "line 1: nested too deep"},
		{"very deep", "x: " + strings.Repeat("[", 2<<20) + "\n", "line 1: nested too deep"},
		{"two docs", "a: 1\n---\nb: 2\n", "line 3: a second document"},
		{"broken", "http: [\n", "line 2: "},
		{"bomb", laughs(9), TooLarge},
		{"bomb with a tag", "t: !x y\n" + laughs(9), TooLarge},
		{"bomb of merges", "t: !x y\na0: &a0 {k: v}\n" + mergeBomb(24), TooLarge},
		{"nested, tag", route + "t: !x " + strings.Repeat("[", 150) + strings.Repeat("]", 150) + "\n", ""},
		{"nested", route + "t: " + strings.Repeat("[", 150) + strings.Repeat("]", 150) + "\n", ""},
		{"bom", "\ufeff" + route, ""},
		{"tag", "http: !!map {routers: !y {a: {rule: !x x, service: s}}}\n", ""},
		{"merge", "b: &b {routers: {a: {rule: x, service: s}}}\nhttp: {<<: *b}\n", ""},
	}
	for _, c := range cases {
		start := time.Now()
		p, err := ReadFile(write(t, "h.yml", []byte(c.text)))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := ""
		if p.Error != nil {
			got = *p.Error
		}
		if !strings.HasPrefix(got, c.want) || (got == "") != (c.want == "") {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if c.want != "" && p.Display.Len() != 0 {
			t.Errorf("%s: shows a part of the file", c.name)
		}
		if routers := asDict(asDict(p.Display.GetOr("http", nil)).GetOr("routers", nil)); strings.Contains(c.text, "service: s") && routers.Len() != 1 {
			t.Errorf("%s: the route is not shown: %v", c.name, p.Display.Keys)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("%s: took %v", c.name, d)
		}
	}
}

func mergeBomb(levels int) string {
	var b strings.Builder
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "a%d: &a%d {<<: [*a%d, *a%d], k%d: v}\n", i, i, i-1, i-1, i)
	}
	return b.String()
}

func TestLargeFileIsLinear(t *testing.T) {
	var b strings.Builder
	b.WriteString("http:\n  routers:\n")
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&b, "    r%d: {rule: Host(`r%d`), service: s%d, middlewares: [m%d]}\n", i, i, i, i)
	}
	b.WriteString("  services:\n")
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&b, "    s%d:\n      loadBalancer:\n        servers:\n          - url: http://10.0.0.1:%d\n", i, i)
	}
	b.WriteString("  middlewares:\n")
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&b, "    m%d:\n      headers:\n        frameDeny: true\n\n", i)
	}
	start := time.Now()
	p, err := ReadFile(write(t, "big.yml", []byte(b.String())))
	if err != nil {
		t.Fatal(err)
	}
	in := &Input{Files: []*Parsed{p}, DisabledRoutes: NewDict(), Ledger: NewDict(), EntryPointMW: func() *Dict { return NewDict() },
		Fetch: func(string) (any, error) { return nil, nil }, LiveTLS: true}
	out, why, err := Build(in)
	if err != nil {
		t.Fatalf("%s %v", why, err)
	}
	if len(out.Apps) != 20000 || len(out.Middlewares) != 20000 {
		t.Fatalf("apps %d middlewares %d", len(out.Apps), len(out.Middlewares))
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("took %v", d)
	}
	t.Logf("20000 routers, services and middlewares: %v", time.Since(start))
}

func TestSelfRouteNameLikeV1(t *testing.T) {
	named := NewDict()
	named.Set("router_name", "web")
	blank := NewDict()
	blank.Set("router_name", "")
	for _, c := range []struct {
		in   any
		want string
	}{{nil, "traefik-manager"}, {[]any{int64(1)}, "traefik-manager"}, {"x", "traefik-manager"}, {named, "web"}, {blank, "traefik-manager"}, {NewDict(), "traefik-manager"}} {
		if got := SelfRouteName(c.in); got != c.want {
			t.Errorf("%v: got %q, want %q", c.in, got, c.want)
		}
	}
}

func TestReadFileOneLongLine(t *testing.T) {
	for _, item := range []string{"web", "w\u00e9b", "\"w\u00e9b"} {
		parts := make([]string, 100000)
		for i := range parts {
			parts[i] = fmt.Sprintf("%s%d", item, i)
			if strings.HasPrefix(item, "\"") {
				parts[i] += "\""
			}
		}
		body := "http: {routers: {r: {rule: \"Host(`a`)\", service: s, entryPoints: [" + strings.Join(parts, ", ") + "]}}}\n"
		p := write(t, "one.yml", []byte(body))
		limit := linearLimit(t, []byte(body))
		start := time.Now()
		got, err := ReadFile(p)
		if err != nil || got.ReadError {
			t.Fatalf("%q: %+v %v", item, got, err)
		}
		if d := time.Since(start); d > limit {
			t.Fatalf("%q: %v, limit %v", item, d, limit)
		}
	}
}

func linearLimit(t *testing.T, src []byte) time.Duration {
	t.Helper()
	start := time.Now()
	var n yaml.Node
	if err := yaml.Unmarshal(src, &n); err != nil {
		t.Fatal(err)
	}
	return time.Second + 10*time.Since(start)
}
