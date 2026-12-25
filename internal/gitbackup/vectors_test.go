package gitbackup

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fakeDNS map[string][]string

func (f fakeDNS) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []netip.Addr
	for _, ip := range ips {
		out = append(out, netip.MustParseAddr(ip))
	}
	return out, nil
}

type vectors struct {
	DNS  map[string][]string `json:"dns"`
	Pins []struct {
		URL          string    `json:"url"`
		Pin          *[]string `json:"pin"`
		Valid        bool      `json:"valid"`
		Unresolvable bool      `json:"unresolvable"`
		Askpass      []string  `json:"askpass"`
	} `json:"pins"`
	Branches [][2]string `json:"branches"`
	Agents   [][]any     `json:"agents"`
	Proxies  []struct {
		Input map[string]string `json:"input"`
		Env   map[string]string `json:"env"`
		URL   string            `json:"url"`
		Pin   *[]string         `json:"pin"`
	} `json:"proxies"`
	Redact [][4]string `json:"redact"`
	Text   []struct {
		Hex, Text, Strip string
	} `json:"text"`
	Script string `json:"askpass_script"`
}

func loadVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func testEnv(t *testing.T, extra map[string]string) func() []string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte(extra["@config"]), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=" + cfg, "GIT_CONFIG_NOSYSTEM=1", "TZ=UTC"}
	for k, v := range extra {
		if k != "@config" {
			env = append(env, k+"="+v)
		}
	}
	return func() []string { return env }
}

func TestAddressVectorsMatchV1(t *testing.T) {
	v := loadVectors(t)
	r := &Runner{BackupDir: t.TempDir(), Resolver: fakeDNS(v.DNS), Environ: testEnv(t, nil), Author: Host}
	allowed := 0
	for _, c := range v.Pins {
		if got := ValidURL(c.URL); got != c.Valid {
			t.Errorf("%q: valid %v, want %v", c.URL, got, c.Valid)
		}
		pin, ok := r.pin(context.Background(), c.URL, "ssh -i /k")
		if ok != (c.Pin != nil) {
			t.Errorf("%q: allowed %v %q, v1 %v", c.URL, ok, pin, c.Pin)
			continue
		}
		if ok {
			allowed++
			if strings.Join(pin, "|") != strings.Join(*c.Pin, "|") {
				t.Errorf("%q: pin %q, want %q", c.URL, pin, *c.Pin)
			}
		}
		if got := r.unresolvable(context.Background(), c.URL); got != c.Unresolvable {
			t.Errorf("%q: unresolvable %v, want %v", c.URL, got, c.Unresolvable)
		}
		scheme, host, ok := askpassTarget(c.URL)
		if ok != (c.Askpass != nil) || (ok && (scheme != c.Askpass[0] || host != c.Askpass[1])) {
			t.Errorf("%q: askpass %q %q %v, want %q", c.URL, scheme, host, ok, c.Askpass)
		}
	}
	if allowed < 200 {
		t.Fatalf("only %d allowed cases", allowed)
	}
}

func TestBranchVectorsMatchV1(t *testing.T) {
	v := loadVectors(t)
	for _, b := range v.Branches {
		if got := SafeBranch(b[0]); got != b[1] {
			t.Errorf("%q: %q, want %q", b[0], got, b[1])
		}
	}
	for _, a := range v.Agents {
		in := a[0].([]any)
		if got := AgentBranch(in[0].(string), in[1].(string), in[2].(string)); got != a[1] {
			t.Errorf("%q: %q, want %q", in, got, a[1])
		}
		if got := AgentRepo(in[2].(string)); got != a[2] {
			t.Errorf("%q: %q, want %q", in, got, a[2])
		}
	}
	head, rest, _ := strings.Cut(askpassScript, "\nfi\n")
	if first, _, _ := strings.Cut(head, "\n"); first+"\n"+rest != v.Script {
		t.Error("the askpass helper differs from v1 in more than its first question")
	}
}

func TestProxyVectorsMatchV1(t *testing.T) {
	v := loadVectors(t)
	for _, c := range v.Proxies {
		in, want := c.Input, c.Env
		r := &Runner{BackupDir: t.TempDir(), Resolver: fakeDNS(v.DNS), Environ: testEnv(t, in), Author: Host}
		rt, ok := r.route(context.Background(), c.URL, nil)
		if ok != (c.Pin != nil) {
			t.Errorf("%v %s: allowed %v, v1 %v", in, c.URL, ok, c.Pin)
			continue
		}
		got := map[string]string{}
		for _, kv := range rt.env {
			k, val, _ := strings.Cut(kv, "=")
			got[k] = val
		}
		if len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
			t.Errorf("%v %s: env %v, want %v", in, c.URL, got, want)
		}
	}
}

func TestTextVectorsMatchV1(t *testing.T) {
	v := loadVectors(t)
	for _, c := range v.Redact {
		if got := Redact(c[0], c[1], c[2]); got != c[3] {
			t.Errorf("%q: %q, want %q", c[0], got, c[3])
		}
	}
	for _, c := range v.Text {
		b, _ := hex.DecodeString(c.Hex)
		if got := pyText(b); got != c.Text {
			t.Errorf("%s: %q, want %q", c.Hex, got, c.Text)
		}
		if got := pyStrip(pyText(b)); got != c.Strip {
			t.Errorf("%s: strip %q, want %q", c.Hex, got, c.Strip)
		}
	}
}

func TestRedactHidesEveryFormOfASecret(t *testing.T) {
	remote := "https://user:p%40ss%2Fword@git.example.test/r.git"
	text := "a tok/en+1 b tok%2Fen%2B1 c p@ss/word d p%40ss%2Fword e user:p%40ss%2Fword"
	got := Redact(text, "tok/en+1", remote)
	for _, s := range []string{"tok", "ss", "word"} {
		if strings.Contains(got, s) {
			t.Errorf("%q still holds %q", got, s)
		}
	}
}

func TestSameRemote(t *testing.T) {
	same := [][2]string{{"https://h/r", "https://h/r/"}, {"HTTPS://H.example/r", "https://h.EXAMPLE/r"}, {" https://h/r", "https://h/r"}, {"git@h:r", "git@h:r"}}
	other := [][2]string{{"https://h/r", "https://h/R"}, {"https://h/r", "http://h/r"}, {"https://h/r", "https://h:8443/r"}, {"https://u@h/r", "https://h/r"},
		{"https://h/r?x", "https://h/r"}, {"", ""}, {"https://h/r", ""}, {"https://U@h/r", "https://u@h/r"}, {"git@h:r", "git@h:R"}}
	for _, c := range same {
		if !SameRemote(c[0], c[1]) {
			t.Errorf("%q", c)
		}
	}
	for _, c := range other {
		if SameRemote(c[0], c[1]) {
			t.Errorf("%q taken as one remote", c)
		}
	}
}
