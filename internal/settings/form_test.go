package settings

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const testKey = "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A="

func jsonStore(t *testing.T, text string) *Store {
	t.Helper()
	s := newStore(t, nil, testKey)
	if err := os.WriteFile(s.Path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixtures(t *testing.T) []string {
	t.Helper()
	list, _ := filepath.Glob(filepath.Join("..", "..", "contract", "upgrade", "fixtures", "*", "config", "manager.yml"))
	if len(list) < 18 {
		t.Fatalf("%d fixtures", len(list))
	}
	return list
}

func TestEveryFixtureConvertsWithTheSameSettings(t *testing.T) {
	for _, path := range fixtures(t) {
		text := content(t, path)
		key := testKey
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(path), ".otp_key")); err == nil {
			key = strings.TrimSpace(string(b))
		}
		s := newStore(t, nil, key)
		os.WriteFile(s.Path, []byte(text), 0o644)
		before := pyJSON(s.Load())
		s.forget()
		for run, want := range []bool{true, false} {
			if done, err := s.Convert(); err != nil || done != want {
				t.Fatalf("%s run %d: %v %v", path, run, done, err)
			}
		}
		if got := content(t, s.Path); !strings.HasPrefix(got, "{\n  \"") {
			t.Errorf("%s: %.40q", path, got)
		}
		s.forget()
		if after := pyJSON(s.Load()); after != before {
			t.Errorf("%s:\n got %s\nwant %s", path, firstDiff(after, before), firstDiff(before, after))
		}
		if content(t, s.Path+ownfile.BackupSuffix) != text {
			t.Errorf("%s: the backup differs", path)
		}
		for _, f := range []string{s.Path, s.Path + ownfile.BackupSuffix} {
			if st, _ := os.Stat(f); st.Mode().Perm()&^0o600 != 0 {
				t.Errorf("%s: %s has mode %o", path, filepath.Base(f), st.Mode().Perm())
			}
		}
		if _, err := s.BumpSessionEpoch(nil); err != nil {
			t.Fatal(err)
		}
		if got := content(t, s.Path); !strings.HasPrefix(got, "{\n  \"") {
			t.Errorf("%s: the next save is not JSON: %.40q", path, got)
		}
	}
}

func converted(t *testing.T) (*Store, string) {
	t.Helper()
	s := jsonStore(t, "domains: [a.test, b.test]\npassword_hash: '$2b$12$abc'\nsetup_complete: true\nauth_enabled: true\nsession_epoch: 4\n")
	if done, err := s.Convert(); !done || err != nil {
		t.Fatal(done, err)
	}
	return s, content(t, s.Path)
}

func TestHandEditsOfTheJSONFormAreRead(t *testing.T) {
	_, text := converted(t)
	for name, c := range map[string]struct {
		text, key string
		want      any
	}{
		"a deleted line":           {strings.Replace(text, "  \"password_hash\": \"$2b$12$abc\",\n", "", 1), "password_hash", ""},
		"the last line deleted":    {strings.Replace(text, ",\n  \"session_epoch\": 4", ",", 1), "session_epoch", int64(0)},
		"a YAML line inside":       {strings.Replace(text, "{\n", "{\n  auth_enabled: false\n", 1), "auth_enabled", true},
		"a YAML line at the end":   {strings.Replace(text, "4\n}", "4\n  auth_enabled: false\n}", 1), "auth_enabled", false},
		"a YAML line after":        {text + "auth_enabled: false\n", "auth_enabled", false},
		"a new password hash":      {text + "password_hash: \"$2b$12$new\"\nsession_epoch: 5\n", "password_hash", "$2b$12$new"},
		"a whole YAML file":        {"password_hash: back\nauth_enabled: true\n", "password_hash", "back"},
		"a comment and a tab":      {strings.Replace(text, "{\n", "{\t# mine\n", 1), "password_hash", "$2b$12$abc"},
		"a byte order mark, CRLFs": {"\ufeff" + strings.ReplaceAll(text, "\n", "\r\n"), "password_hash", "$2b$12$abc"},
	} {
		s := jsonStore(t, c.text)
		got, unreadable := s.LoadState()
		if v, _ := got.Get(c.key); unreadable != "" || v != c.want {
			t.Errorf("%s: %s is %v, want %v, unreadable %q", name, c.key, v, c.want, unreadable)
			continue
		}
		if err := s.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if after, _ := s.Load().Get(c.key); after != c.want || !strings.HasPrefix(content(t, s.Path), "{") {
			t.Errorf("%s: after a save %s is %v", name, c.key, after)
		}
	}
}

func TestAFileNobodyCanReadIsNeverReplaced(t *testing.T) {
	_, text := converted(t)
	bad := map[string]string{"not UTF-8": "password_hash: \xff\n", "a list": "- a\n", "broken YAML": "password_hash: [x\n", "text": "hello\n",
		"a number out of range": "route_check_interval: .inf\npassword_hash: x\n"}
	for i := 1; i < len(text)-1; i += 1 + i%7 {
		bad[fmt.Sprintf("cut after %d", i)] = text[:i]
	}
	for name, body := range bad {
		s := jsonStore(t, body)
		var logs bytes.Buffer
		s.Error = log.New(&logs, "", 0)
		got, unreadable := s.LoadState()
		if unreadable == "" {
			t.Errorf("%s: read as %s", name, pyJSON(got))
			continue
		}
		_, epochErr := s.BumpSessionEpoch(nil)
		_, modifyErr := s.Modify(func(yamlrt.Map) Changes { return Changes{{Key: "password_hash", Value: "new"}} })
		_, sealErr := s.Seal()
		done, convertErr := s.Convert()
		var refused *UnreadableError
		if !errors.As(s.Update(nil), &refused) || !errors.As(epochErr, &refused) || !errors.As(modifyErr, &refused) || sealErr != nil || done || convertErr == nil {
			t.Errorf("%s: %v %v %v %v", name, epochErr, modifyErr, sealErr, convertErr)
		}
		if content(t, s.Path) != body {
			t.Errorf("%s: replaced", name)
		}
		if _, err := os.Stat(s.Path + ownfile.BackupSuffix); err == nil {
			t.Errorf("%s: a backup was made", name)
		}
	}
}

func TestAPipeOrAFolderAsSettingsFileIsRefusedWithoutWaiting(t *testing.T) {
	for name, make := range map[string]func(string) error{
		"pipe":   func(p string) error { return syscall.Mkfifo(p, 0o600) },
		"folder": func(p string) error { return os.Mkdir(p, 0o700) },
	} {
		s := newStore(t, nil, testKey)
		if err := make(s.Path); err != nil {
			t.Fatal(err)
		}
		done := produce(func() error { return s.Update(nil) })
		select {
		case err := <-done:
			var refused *UnreadableError
			if !errors.As(err, &refused) {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: waits", name)
		}
		if st, err := os.Lstat(s.Path); err != nil || st.Mode().IsRegular() {
			t.Errorf("%s: replaced", name)
		}
	}
}

func produce(fn func() error) <-chan error {
	out := make(chan error, 1)
	go func() { out <- fn() }()
	return out
}

func TestSealEncryptsPlainSecretsAndTheBackupHoldsNone(t *testing.T) {
	const plain = "oidc_client_secret: hand-written\npassword_hash: x\nnotification_channels: [{kind: gotify, token: hand-written, id: c1, name: n}]\n"
	for _, command := range []bool{false, true} {
		s := jsonStore(t, plain)
		s.Load()
		if command {
			if _, err := s.BumpSessionEpoch(nil); err != nil {
				t.Fatal(err)
			}
		}
		for run, want := range []bool{!command, false} {
			if sealed, err := s.Seal(); sealed != want || err != nil {
				t.Fatalf("as the first program %v, run %d: %v %v", command, run, sealed, err)
			}
		}
		if _, err := s.Convert(); err != nil {
			t.Fatal(err)
		}
		text := content(t, s.Path) + content(t, s.Path+ownfile.BackupSuffix)
		if strings.Contains(text, "hand-written") || !strings.HasPrefix(text, "{") {
			t.Errorf("as the first program %v: %s", command, text)
		}
		s.forget()
		if v, _ := s.Load().Get("oidc_client_secret"); v != "hand-written" {
			t.Errorf("as the first program %v: the secret reads %v", command, v)
		}
	}
}

func TestALinkIsReadAndTheTargetIsNotWritten(t *testing.T) {
	s := newStore(t, nil, testKey)
	target := filepath.Join(t.TempDir(), "real.yml")
	os.WriteFile(target, []byte("password_hash: x\n"), 0o600)
	os.Symlink(target, s.Path)
	if err := s.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}}); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Load().Get("password_hash"); v != "x" || content(t, target) != "password_hash: x\n" {
		t.Errorf("%v, target %q", v, content(t, target))
	}
}
