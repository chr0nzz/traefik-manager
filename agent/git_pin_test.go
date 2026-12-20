package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"reflect"
	"strings"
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
