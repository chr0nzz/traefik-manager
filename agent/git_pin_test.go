package main

import (
	"context"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const pinName = "pinned-repo.example.invalid"

func fakeLookup(t *testing.T, answer func(host string) []string) {
	t.Helper()
	prev := lookupIP
	lookupIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if a, err := netip.ParseAddr(host); err == nil {
			return []netip.Addr{a}, nil
		}
		ips := answer(host)
		if ips == nil {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		var out []netip.Addr
		for _, ip := range ips {
			out = append(out, netip.MustParseAddr(ip))
		}
		return out, nil
	}
	t.Cleanup(func() { lookupIP = prev })
}

func TestSSRFOKRefusesWhatTheHostRefuses(t *testing.T) {
	cases := map[string]bool{
		"http://[::1]/repo.git":                false,
		"http://[::ffff:169.254.1.1]/repo.git": false,
		"http://[100::1]/repo.git":             false,
		"http://[64:ff9b::a9fe:1]/repo.git":    false,
		"http://[2001:db8::1]/repo.git":        true,
		"http://[::ffff:10.0.0.1]/repo.git":    true,
	}
	for raw, want := range cases {
		if got := ssrfOK(raw); got != want {
			t.Errorf("%s: got %v want %v", raw, got, want)
		}
	}
}

func TestGitPinNamesTheCheckedAddresses(t *testing.T) {
	fakeLookup(t, func(string) []string { return []string{"203.0.113.5", "2001:db8::5", "203.0.113.5"} })
	pin, ok := gitPin("https://"+pinName+"/r.git", "ssh")
	want := []string{"-c", "http.curloptResolve=" + pinName + ":443:203.0.113.5,[2001:db8::5]"}
	if !ok || !reflect.DeepEqual(pin, want) {
		t.Fatalf("%v %v", pin, ok)
	}
	pin, ok = gitPin("http://"+pinName+":8080/r.git", "ssh")
	if !ok || pin[1] != "http.curloptResolve="+pinName+":8080:203.0.113.5,[2001:db8::5]" {
		t.Fatalf("%v %v", pin, ok)
	}
}

func TestGitPinRefusesBlockedOrMissingAddresses(t *testing.T) {
	for _, ips := range [][]string{{"169.254.169.254"}, {"203.0.113.5", "::1"}, nil} {
		fakeLookup(t, func(string) []string { return ips })
		if _, ok := gitPin("https://"+pinName+"/r.git", "ssh"); ok {
			t.Errorf("%v allowed", ips)
		}
	}
}

func TestGitPinPinsSSHAddressLiterals(t *testing.T) {
	cases := map[string]string{
		"ssh://git@10.0.0.5/r.git":           "core.sshCommand=ssh -i '/k' -o HostName=10.0.0.5",
		"ssh://git@[2001:db8::1]:2222/r.git": "core.sshCommand=ssh -i '/k' -o HostName=2001:db8::1",
	}
	for raw, want := range cases {
		pin, ok := gitPin(raw, "ssh -i '/k'")
		if !ok || len(pin) != 2 || pin[1] != want {
			t.Errorf("%s: %v %v", raw, pin, ok)
		}
	}
}

func TestGitPinRefusesAmbiguousAddresses(t *testing.T) {
	for _, raw := range []string{"ssh://203.0.113.5#@169.254.169.254/r", "ssh://203.0.113.5?@169.254.169.254/r",
		"git://203.0.113.5#@169.254.169.254/r", "https://a@b@203.0.113.5/r", "ssh://git@203.0.113.5\\x/r"} {
		if _, ok := gitPin(raw, "ssh"); ok {
			t.Errorf("%s allowed", raw)
		}
	}
	a := gitTestApp(t, "")
	w := postGitTest(a, map[string]string{"repo_url": "ssh://203.0.113.5#@169.254.169.254/r"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}

func TestGitPinLowersTheHostKeyAlias(t *testing.T) {
	fakeLookup(t, func(string) []string { return []string{"203.0.113.5"} })
	pin, ok := gitPin("ssh://git@Pinned-Repo.Example.Invalid/r.git", "ssh")
	if !ok || pin[1] != "core.sshCommand=ssh -o HostName=203.0.113.5 -o HostKeyAlias='"+pinName+"'" {
		t.Fatalf("%v %v", pin, ok)
	}
}

func TestGitPinSkipsAddressLiterals(t *testing.T) {
	for _, raw := range []string{"git://10.0.0.5/r.git", "http://10.0.0.5/r.git", "http://[2001:db8::1]/r.git"} {
		if pin, ok := gitPin(raw, "ssh"); !ok || pin != nil {
			t.Errorf("%s: %v %v", raw, pin, ok)
		}
	}
}

func TestGitTestRefusesAChangedAnswer(t *testing.T) {
	calls := 0
	fakeLookup(t, func(string) []string {
		calls++
		if calls == 1 {
			return []string{"169.254.169.254"}
		}
		return []string{"203.0.113.5"}
	})
	a := gitTestApp(t, "")
	w := postGitTest(a, map[string]string{"repo_url": "https://" + pinName + "/r.git"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "not allowed") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
}

func TestGitConnectsToTheCheckedAddress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	fakeLookup(t, func(string) []string { return []string{"127.0.0.1"} })
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	a := gitTestApp(t, "")
	postGitTest(a, map[string]string{"repo_url": "http://" + pinName + ":" + port + "/r.git"})
	if hits.Load() == 0 {
		t.Fatal("git did not use the checked address")
	}
}

func TestGitPinPinsSSHAndGit(t *testing.T) {
	fakeLookup(t, func(string) []string { return []string{"203.0.113.5", "2001:db8::5"} })
	cases := map[string]string{
		"ssh://git@" + pinName + "/r.git":      "core.sshCommand=ssh -i '/k' -o HostName=203.0.113.5 -o HostKeyAlias='" + pinName + "'",
		"ssh://git@" + pinName + ":2222/r.git": "core.sshCommand=ssh -i '/k' -o HostName=203.0.113.5 -o HostKeyAlias='[" + pinName + "]:2222'",
		"git://" + pinName + "/r.git":          "url.git://203.0.113.5:9418.insteadOf=git://" + pinName,
		"GIT://" + pinName + ":9000/r.git":     "url.git://203.0.113.5:9000.insteadOf=GIT://" + pinName + ":9000",
	}
	for raw, want := range cases {
		pin, ok := gitPin(raw, "ssh -i '/k'")
		if !ok || len(pin) != 2 || pin[0] != "-c" || pin[1] != want {
			t.Errorf("%s: %v %v", raw, pin, ok)
		}
	}
	fakeLookup(t, func(string) []string { return []string{"169.254.169.254"} })
	for _, raw := range []string{"ssh://git@" + pinName + "/r.git", "git://" + pinName + "/r.git"} {
		if _, ok := gitPin(raw, "ssh"); ok {
			t.Errorf("%s allowed", raw)
		}
	}
	if _, ok := gitPin("ftp://"+pinName+"/r.git", "ssh"); ok {
		t.Error("unknown scheme allowed")
	}
}

func TestGitSSHBaseKeepsTheConfiguredCommand(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /keys/id")
	if got := gitSSHBase(""); got != "ssh -i /keys/id" {
		t.Fatal(got)
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "/opt/my ssh")
	if got := gitSSHBase(""); got != "'/opt/my ssh'" {
		t.Fatal(got)
	}
}

func countingListener(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var hits atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, &hits
}

func TestGitTestPinsSSHAndGitToTheCheckedAddress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	fakeLookup(t, func(string) []string { return []string{"127.0.0.1"} })
	for _, scheme := range []string{"git", "ssh"} {
		if scheme == "ssh" {
			if _, err := exec.LookPath("ssh"); err != nil {
				continue
			}
			t.Setenv("GIT_SSH_COMMAND", "ssh -F /dev/null -o BatchMode=yes -o ConnectTimeout=5")
		}
		port, hits := countingListener(t)
		a := gitTestApp(t, "")
		postGitTest(a, map[string]string{"repo_url": scheme + "://" + pinName + ":" + port + "/r.git"})
		if hits.Load() == 0 {
			t.Errorf("%s: git did not use the checked address", scheme)
		}
	}
}

func TestGitPushRefusesABlockedAddress(t *testing.T) {
	fakeLookup(t, func(string) []string { return []string{"169.254.169.254"} })
	a := gitTestApp(t, "https://"+pinName+"/r.git")
	a.cfg.GitBackupBranch = "main"
	err := a.gitPush("backup", "")
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("got %v", err)
	}
	if _, statErr := os.Stat(a.gitRepoDir()); statErr == nil {
		t.Fatal("repo created for a refused address")
	}
}

func TestGitPushConnectsToTheCheckedAddress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	fakeLookup(t, func(string) []string { return []string{"127.0.0.1"} })
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	a := gitTestApp(t, "http://"+pinName+":"+port+"/r.git")
	a.cfg.GitBackupBranch = "main"
	a.cfg.GitBackupCommitMsg = "backup"
	a.gitPush("backup", "")
	if hits.Load() == 0 {
		t.Fatal("git did not use the checked address")
	}
}

func TestGitRunDropsSSHEnvWhenPinned(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(bin+"/git", []byte("#!/bin/sh\n/usr/bin/env\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /keys/id")
	t.Setenv("GIT_SSH", "/usr/bin/ssh")
	a := gitTestApp(t, "")
	out, _, _ := a.gitRun([]string{"-c", "core.sshCommand=ssh -o HostName=203.0.113.5", "ls-remote"}, t.TempDir())
	if strings.Contains(out, "GIT_SSH_COMMAND=") || strings.Contains(out, "GIT_SSH=") {
		t.Fatalf("ssh env kept: %s", out)
	}
	out, _, _ = a.gitRun([]string{"ls-remote"}, t.TempDir())
	if !strings.Contains(out, "GIT_SSH_COMMAND=ssh -i /keys/id") {
		t.Fatal("ssh env dropped without a pin")
	}
}

func clearProxyEnv(t *testing.T) string {
	t.Helper()
	for _, n := range []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY",
		"no_proxy", "NO_PROXY", "GIT_PROXY_COMMAND", "GIT_SSH_COMMAND", "GIT_SSH"} {
		t.Setenv(n, "")
		os.Unsetenv(n)
	}
	cfg := t.TempDir() + "/gitconfig"
	if err := os.WriteFile(cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return cfg
}

const testProxy = "http://proxy.example.test:3128"

func TestGitPushProxyValue(t *testing.T) {
	https := "https://" + pinName + "/r.git"
	http := "http://" + pinName + "/r.git"
	cases := []struct {
		env  map[string]string
		url  string
		want string
	}{
		{nil, https, ""},
		{map[string]string{"https_proxy": testProxy}, https, testProxy},
		{map[string]string{"HTTPS_PROXY": testProxy}, https, testProxy},
		{map[string]string{"HTTPS_PROXY": "http://upper:1", "https_proxy": testProxy}, https, testProxy},
		{map[string]string{"all_proxy": testProxy}, http, testProxy},
		{map[string]string{"ALL_PROXY": "http://upper:1", "all_proxy": testProxy}, http, testProxy},
		{map[string]string{"http_proxy": testProxy}, http, testProxy},
		{map[string]string{"http_proxy": testProxy}, https, ""},
		{map[string]string{"https_proxy": testProxy}, http, ""},
		{map[string]string{"HTTP_PROXY": testProxy}, http, ""},
		{map[string]string{"https_proxy": testProxy, "no_proxy": "example.invalid"}, https, ""},
		{map[string]string{"https_proxy": testProxy, "NO_PROXY": "*"}, https, ""},
		{map[string]string{"https_proxy": " "}, https, ""},
		{map[string]string{"HTTPS_PROXY": testProxy, "https_proxy": ""}, https, ""},
		{map[string]string{"https_proxy": "", "ALL_PROXY": testProxy}, https, ""},
		{map[string]string{"http_proxy": "", "all_proxy": testProxy}, http, ""},
		{map[string]string{"https_proxy": "proxy.example.test:3128"}, https, ""},
		{map[string]string{"https_proxy": "socks-proxy:1080"}, https, ""},
		{map[string]string{"https_proxy": "socks5.corp.test:1080"}, https, ""},
		{map[string]string{"https_proxy": "SOCKS5h://p:1080"}, https, ""},
		{map[string]string{"https_proxy": "HTTP://p:1"}, https, ""},
		{map[string]string{"https_proxy": "socks5h://p:1080"}, https, "socks5h://p:1080"},
		{map[string]string{"https_proxy": "socks4a://p:1080"}, https, "socks4a://p:1080"},
		{map[string]string{"https_proxy": "socks5://p:1080"}, https, ""},
		{map[string]string{"https_proxy": "socks4://p:1080"}, https, ""},
		{map[string]string{"https_proxy": "http://p:1\nx"}, https, ""},
		{map[string]string{"GIT_PROXY_COMMAND": "/usr/bin/proxy"}, "git://" + pinName + "/r.git", ""},
		{map[string]string{"https_proxy": testProxy}, "ssh://git@" + pinName + "/r.git", ""},
		{map[string]string{"https_proxy": testProxy}, "file:///tmp/r.git", ""},
	}
	for i, tc := range cases {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			clearProxyEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := gitPushProxy(tc.url, ""); got != tc.want {
				t.Errorf("%v %s: got %q want %q", tc.env, tc.url, got, tc.want)
			}
		})
	}
}

func TestGitConfigProxyWinsAndCanTurnItOff(t *testing.T) {
	cfg := clearProxyEnv(t)
	t.Setenv("https_proxy", "http://env:1")
	write := func(body string) {
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("[http \"https://" + pinName + "\"]\n\tproxy = " + testProxy + "\n")
	if got := gitPushProxy("https://"+pinName+"/r.git", ""); got != testProxy {
		t.Errorf("config proxy: %q", got)
	}
	if got := gitPushProxy("https://other.example.test/r.git", ""); got != "http://env:1" {
		t.Errorf("env proxy: %q", got)
	}
	write("[http]\n\tproxy =\n")
	if got := gitPushProxy("https://"+pinName+"/r.git", ""); got != "" {
		t.Errorf("empty config proxy: %q", got)
	}
	write("[http\n")
	if got := gitPushProxy("https://"+pinName+"/r.git", ""); got != "" {
		t.Errorf("broken config: %q", got)
	}
}

func TestAProxyNeverLetsABlockedAddressThrough(t *testing.T) {
	cases := map[string][]string{
		"https://2852039166/r.git":                              {"169.254.169.254"},
		"https://169.254.169.254/r.git":                         nil,
		"https://metadata.google.internal./r.git":               {"169.254.169.254"},
		"https://" + pinName + "/r.git":                         {"169.254.169.254"},
		"https://%31%36%39.254.169.254/r.git":                   nil,
		"https://%61a.invalid/r.git":                            nil,
		"https://１６９.２５４.１６９.２５４/r.git":                         nil,
		"https://straße.invalid/r.git":                          nil,
		"https://unresolved.example.invalid#@169.254.169.254/r": nil,
		"ssh://git@unresolved.example.invalid/r.git":            nil,
		"git://unresolved.example.invalid/r.git":                nil,
	}
	for raw, answer := range cases {
		clearProxyEnv(t)
		t.Setenv("https_proxy", "http://127.0.0.1:1")
		t.Setenv("GIT_SSH_COMMAND", `ssh -o ProxyCommand="nc %h %p"`)
		t.Setenv("GIT_PROXY_COMMAND", "/bin/false")
		answer := answer
		fakeLookup(t, func(string) []string { return answer })
		if _, _, ok := gitPushPin(raw, ""); ok {
			t.Errorf("%s: allowed", raw)
		}
		a := gitTestApp(t, raw)
		a.cfg.GitBackupBranch = "main"
		if err := a.gitPush("backup", ""); err == nil || !(strings.Contains(err.Error(), "not allowed") || strings.Contains(err.Error(), "scheme")) {
			t.Errorf("%s: push got %v", raw, err)
		}
	}
}

func TestGitPushThroughAProxyNamesTheProxy(t *testing.T) {
	clearProxyEnv(t)
	proxy := "http://user:proxy-secret@127.0.0.1:1"
	t.Setenv("https_proxy", proxy)
	t.Setenv("no_proxy", "other.example.test")
	t.Setenv("NO_PROXY", "other.example.test")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "kept")
	fakeLookup(t, func(string) []string { return nil })
	pin, env, ok := gitPushPin("https://"+pinName+"/r.git", "")
	want := []string{"no_proxy=", "NO_PROXY=", "GIT_CONFIG_KEY_1=http.proxy", "GIT_CONFIG_VALUE_1=" + proxy,
		"GIT_CONFIG_KEY_2=remote.origin.proxy", "GIT_CONFIG_VALUE_2=" + proxy, "GIT_CONFIG_COUNT=3"}
	if !ok || pin != nil || !reflect.DeepEqual(env, want) {
		t.Fatalf("%v %v %v", pin, env, ok)
	}
	for _, count := range []string{"x", "-1"} {
		t.Setenv("GIT_CONFIG_COUNT", count)
		if _, _, ok := gitPushPin("https://"+pinName+"/r.git", ""); ok {
			t.Errorf("GIT_CONFIG_COUNT=%s allowed", count)
		}
	}
	t.Setenv("GIT_CONFIG_COUNT", "1")
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		return
	}
	bin := t.TempDir()
	log := bin + "/run.log"
	script := "#!/bin/sh\ncase \" $* \" in *\" clone \"*|*\" pull \"*|*\" fetch \"*|*\" push \"*) { echo \"ARGS $*\"; /usr/bin/env | grep -E '^(no_proxy|NO_PROXY|GIT_CONFIG_[A-Z0-9_]+)='; } >> " + log + " ;; esac\nexec /usr/bin/git \"$@\"\n"
	if err := os.WriteFile(bin+"/git", []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a := gitTestApp(t, "https://"+pinName+"/r.git")
	a.cfg.GitBackupBranch = "main"
	a.cfg.GitBackupCommitMsg = "backup"
	if err := a.gitPush("backup", ""); err != nil && strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("refused through a proxy: %v", err)
	}
	got, _ := os.ReadFile(log)
	text := string(got)
	if !strings.Contains(text, "ARGS ") {
		t.Fatal("git did not run")
	}
	for _, w := range want {
		if !strings.Contains(text, w+"\n") {
			t.Errorf("missing %q in\n%s", w, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "ARGS ") && strings.Contains(line, "proxy-secret") {
			t.Errorf("proxy password on the command line: %s", line)
		}
		if strings.HasPrefix(line, "ARGS ") && strings.Contains(line, " clone ") && !strings.Contains(line, " clone --origin origin ") {
			t.Errorf("clone without --origin origin: %s", line)
		}
	}
}

func TestGitPushWithoutAProxyKeepsTheAddressCheck(t *testing.T) {
	for _, env := range []map[string]string{nil, {"https_proxy": "http://127.0.0.1:1", "no_proxy": pinName}} {
		clearProxyEnv(t)
		for k, v := range env {
			t.Setenv(k, v)
		}
		fakeLookup(t, func(string) []string { return nil })
		a := gitTestApp(t, "https://"+pinName+"/r.git")
		a.cfg.GitBackupBranch = "main"
		if err := a.gitPush("backup", ""); err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("%v: got %v", env, err)
		}
	}
}

func TestNumericHostsAreNeverUnresolvable(t *testing.T) {
	fakeLookup(t, func(string) []string { return nil })
	for _, host := range []string{"2852039166", "0xa9fea9fe", "169.254.43518", "0251.0376.0251.0376", "127.0.0.2.", "127.1", "0x7f.1", "0"} {
		if gitUnresolvable("https://" + host + "/r.git") {
			t.Errorf("%s counted as unresolvable", host)
		}
	}
	if !gitUnresolvable("https://"+pinName+"/r.git") || !gitUnresolvable("https://u@"+strings.ToUpper(pinName)+":8443/r.git") {
		t.Error("a missing name is unresolvable")
	}
}

func TestATemporaryDNSFailureIsNotUnresolvable(t *testing.T) {
	prev := lookupIP
	lookupIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "server misbehaving", Name: host, IsTemporary: true}
	}
	t.Cleanup(func() { lookupIP = prev })
	if gitUnresolvable("https://" + pinName + "/r.git") {
		t.Error("temporary failure counted as unresolvable")
	}
}

func TestOnlyHTTPHostsCanBeUnresolvable(t *testing.T) {
	fakeLookup(t, func(string) []string { return nil })
	for _, raw := range []string{"ssh://git@" + pinName + "/r.git", "git://" + pinName + "/r.git"} {
		if gitUnresolvable(raw) {
			t.Errorf("%s counted as unresolvable", raw)
		}
	}
}

func TestRealGitUsesTheNamedProxy(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git not available")
	}
	for i, hostile := range []struct {
		env    map[string]string
		config string
	}{
		{map[string]string{"https_proxy": "{P}"}, ""},
		{map[string]string{"https_proxy": "{P}", "no_proxy": "*"}, "[http]\n\tproxy = {P}\n[remote \"origin\"]\n\tproxy =\n"},
		{map[string]string{"https_proxy": "{P}", "NO_PROXY": pinName}, "[http]\n\tproxy = {P}\n[clone]\n\tdefaultRemoteName = other\n"},
	} {
		cfg := clearProxyEnv(t)
		port, hits := countingListener(t)
		proxy := "http://127.0.0.1:" + port
		for k, v := range hostile.env {
			t.Setenv(k, strings.ReplaceAll(v, "{P}", proxy))
		}
		if err := os.WriteFile(cfg, []byte(strings.ReplaceAll(hostile.config, "{P}", proxy)), 0o600); err != nil {
			t.Fatal(err)
		}
		forced, ok := proxyEnv(proxy)
		if !ok {
			t.Fatal("proxyEnv refused")
		}
		cmd := exec.Command("/usr/bin/git", "clone", "--origin", "origin", "--", "https://"+pinName+"/r.git", ".")
		cmd.Dir = t.TempDir()
		cmd.Env = append(append(os.Environ(), forced...), "GIT_TERMINAL_PROMPT=0")
		cmd.Run()
		if hits.Load() == 0 {
			t.Errorf("case %d: git did not go through the named proxy", i)
		}
	}
}

func TestAnOverridingGitConfigParameterRefuses(t *testing.T) {
	for _, params := range []string{"'remote.origin.proxy'=''", "'remote.origin.proxy'='socks5://p:1080'"} {
		clearProxyEnv(t)
		t.Setenv("GIT_CONFIG_PARAMETERS", "")
		os.Unsetenv("GIT_CONFIG_PARAMETERS")
		t.Setenv("https_proxy", "http://127.0.0.1:1")
		fakeLookup(t, func(string) []string { return nil })
		if _, _, ok := gitPushPin("https://"+pinName+"/r.git", ""); !ok {
			t.Fatal("plain proxy refused")
		}
		t.Setenv("GIT_CONFIG_PARAMETERS", params)
		if _, _, ok := gitPushPin("https://"+pinName+"/r.git", ""); ok {
			t.Errorf("%s: allowed", params)
		}
	}
}

func runAskpass(t *testing.T, a *App, raw, prompt string) string {
	t.Helper()
	path, err := a.gitAskpassScript()
	if err != nil {
		t.Fatal(err)
	}
	scheme, host, ok := askpassTarget(raw)
	if !ok {
		t.Fatalf("%s: no target", raw)
	}
	cmd := exec.Command(path, prompt)
	cmd.Env = append(os.Environ(), "GIT_ASKPASS_USER=repo-user", "GIT_ASKPASS_PASS=REPO-TOKEN",
		"GIT_ASKPASS_SCHEME="+scheme, "GIT_ASKPASS_HOST="+host)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestAskpassAnswersOnlyTheRepository(t *testing.T) {
	a := gitTestApp(t, "")
	cases := []struct{ url, prompt, want string }{
		{"https://git.example.test/r.git", "Username for 'https://git.example.test': ", "repo-user"},
		{"https://git.example.test/r.git", "Password for 'https://git.example.test': ", "REPO-TOKEN"},
		{"https://git.example.test/r.git", "Password for 'https://repo-user@git.example.test': ", "REPO-TOKEN"},
		{"https://Git.Example.TEST:8443/r.git", "Password for 'https://Git.Example.TEST:8443': ", "REPO-TOKEN"},
		{"https://git.example.test/r.git", "Password for 'https://git.example.test/r.git': ", "REPO-TOKEN"},
		{"https://git.example.test/r.git", "Password for 'http://puser@proxy.example.test:3128': ", ""},
		{"https://git.example.test/r.git", "Username for 'http://proxy.example.test:3128': ", ""},
		{"https://git.example.test/r.git", "Password for 'https://git.example.test.evil.test': ", ""},
		{"https://git.example.test/r.git", "Password for 'https://evil.test/git.example.test': ", ""},
		{"https://git.example.test/r.git", "Password for 'http://git.example.test': ", ""},
		{"https://git.example.test:8443/r.git", "Password for 'https://git.example.test': ", ""},
		{"https://git.example.test/r.git", "Enter passphrase for key '/root/.ssh/id_ed25519': ", ""},
		{"https://[2001:DB8::1]:8443/r.git", "Password for 'https://[2001:db8::1]:8443': ", "REPO-TOKEN"},
		{"https://[2001:db8::1]/r.git", "Password for 'https://[2001:db8::2]': ", ""},
	}
	for _, tc := range cases {
		if got := runAskpass(t, a, tc.url, tc.prompt); got != tc.want {
			t.Errorf("%s %q: got %q want %q", tc.url, tc.prompt, got, tc.want)
		}
	}
	for _, raw := range []string{"https://ho*st/r", "https://ho'st/r", "https://h st/r", "https://[::1/r", "https://a[b]/r", "https://[x]/r", "nourl", ""} {
		if _, _, ok := askpassTarget(raw); ok {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestAskpassScriptIsRewritten(t *testing.T) {
	a := gitTestApp(t, "")
	old := filepath.Join(a.cfg.BackupDir, ".git-askpass.sh")
	if err := os.WriteFile(old, []byte("#!/bin/sh\nprintf '%s' \"$GIT_ASKPASS_PASS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := a.gitAskpassScript()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	st, _ := os.Stat(path)
	if string(b) != askpassScript || st.Mode().Perm() != 0o700 {
		t.Fatalf("not rewritten: %q %v", b, st.Mode())
	}
}

func TestRealGitSendsTheTokenOnlyToTheRepository(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git not available")
	}
	clearProxyEnv(t)
	bin := t.TempDir()
	if err := os.Symlink("/usr/bin/git", bin+"/git"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	type seen struct {
		mu  sync.Mutex
		got []string
	}
	serve := func(proxy bool) (*httptest.Server, *seen) {
		s := &seen{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.got = append(s.got, r.Header.Get("Authorization")+r.Header.Get("Proxy-Authorization"))
			s.mu.Unlock()
			if proxy {
				w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
				w.WriteHeader(http.StatusProxyAuthRequired)
				return
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="r"`)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		t.Cleanup(srv.Close)
		return srv, s
	}
	repo, repoSeen := serve(false)
	proxy, proxySeen := serve(true)
	a := gitTestApp(t, "")
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("repo-user:REPO-TOKEN"))
	a.gitRun([]string{"ls-remote", "--", repo.URL + "/r.git"}, t.TempDir(), gitCreds{username: "repo-user", token: "REPO-TOKEN", url: repo.URL + "/r.git"})
	repoSeen.mu.Lock()
	found := false
	for _, h := range repoSeen.got {
		found = found || h == want
	}
	repoSeen.mu.Unlock()
	if !found {
		t.Fatalf("repository did not get the token: %v", repoSeen.got)
	}
	pu := strings.Replace(proxy.URL, "http://", "http://puser@", 1)
	a.gitRun([]string{"-c", "http.proxy=" + pu, "ls-remote", "--", "http://repo.example.invalid/r.git"}, t.TempDir(),
		gitCreds{username: "repo-user", token: "REPO-TOKEN", url: "http://repo.example.invalid/r.git"})
	proxySeen.mu.Lock()
	defer proxySeen.mu.Unlock()
	if len(proxySeen.got) == 0 {
		t.Fatal("proxy not used")
	}
	for _, h := range proxySeen.got {
		if h == "" {
			continue
		}
		raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(h, "Basic "))
		if strings.Contains(string(raw), "REPO-TOKEN") {
			t.Fatalf("token sent to the proxy: %s", raw)
		}
	}
}

func TestGitPinTakesPlainAddressesOnly(t *testing.T) {
	for _, raw := range []string{
		"ssh://git@[2001:db8::1%25a;b]/r.git", "ssh://git@[2001:db8::1%25a$b]:2222/r.git", "ssh://git@[2001:db8::1%253]/r.git",
		"https://[2001:db8::1%25eth0]/r.git", "git://[2001:db8::1%25eth0]/r.git",
	} {
		if pin, ok := gitPin(raw, "ssh"); ok || pin != nil {
			t.Errorf("%s: %q %v", raw, pin, ok)
		}
		if pin, ok := gitPinChecked(raw, ""); ok || pin != nil {
			t.Errorf("%s checked: %q %v", raw, pin, ok)
		}
	}
}
