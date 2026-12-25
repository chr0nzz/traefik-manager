package agentrole

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
)

func notRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
}

func messages(a *inside) string {
	items, _ := a.events.since(0)
	return jsonText(items)
}

func TestAnUnreadableKeyFileIsNeverWrittenOver(t *testing.T) {
	notRoot(t)
	cases := map[string]func(path string) (undo func()){
		"no permission": func(path string) func() { os.Chmod(path, 0); return func() { os.Chmod(path, 0o600) } },
		"folder closed": func(path string) func() {
			os.Chmod(filepath.Dir(path), 0o200)
			return func() { os.Chmod(filepath.Dir(path), 0o700) }
		},
		"a folder": func(path string) func() {
			os.Rename(path, path+".kept")
			os.Mkdir(path, 0o700)
			return func() { os.Remove(path); os.Rename(path+".kept", path) }
		},
		"a pipe": func(path string) func() {
			os.Rename(path, path+".kept")
			syscall.Mkfifo(path, 0o600)
			return func() { os.Remove(path); os.Rename(path+".kept", path) }
		},
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			before := within(t, dir)
			id, key, err := before.keys.create("phone")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "backups", keyFile)
			was, _ := os.ReadFile(path)
			undo := breakIt(path)
			defer undo()
			a := within(t, dir)
			if !strings.Contains(messages(a), "cannot be read") || !strings.Contains(a.out.String(), "cannot be read") {
				t.Errorf("no event or log line: %s", messages(a))
			}
			for _, c := range [][3]string{{"POST", "/api/keys", `{"name":"new"}`}, {"DELETE", "/api/keys/" + id, ""}, {"GET", "/api/keys", ""}} {
				if w := a.ask(c[0], c[1], c[2], mainKey); w.Code != 503 || codeOf(w) != "keys_unreadable" {
					t.Errorf("%s %s: %d %s", c[0], c[1], w.Code, w.Body)
				}
			}
			if w := a.ask("GET", "/api/events", "", mainKey); w.Code != 200 {
				t.Errorf("the main key: %d", w.Code)
			}
			if w := a.ask("GET", "/api/events", "", key); w.Code != 401 {
				t.Errorf("an extra key: %d", w.Code)
			}
			if n := strings.Count(messages(a), "cannot be read"); n != 1 {
				t.Errorf("told %d times", n)
			}
			undo()
			if now, _ := os.ReadFile(path); !bytes.Equal(was, now) {
				t.Fatalf("the key file changed: %s", now)
			}
			if w := a.ask("GET", "/api/keys", "", mainKey); w.Code != 200 || !strings.Contains(w.Body.String(), id) {
				t.Errorf("after the repair: %d %s", w.Code, w.Body)
			}
			if w := a.ask("GET", "/api/events", "", key); w.Code != 200 {
				t.Errorf("an extra key after the repair: %d", w.Code)
			}
		})
	}
}

func TestADeleteIsOnlyAnsweredOnceItIsWritten(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir)
	id, key, err := a.keys.create("phone")
	if err != nil {
		t.Fatal(err)
	}
	a.keys.usedSaved = time.Now().Add(time.Hour)
	real := a.keys.write
	a.keys.write = func(string, []byte) error { return errors.New("disk full") }
	w := a.ask("DELETE", "/api/keys/"+id, "", mainKey)
	if w.Code != 500 || codeOf(w) != "key_delete_failed" || !strings.Contains(w.Body.String(), "still works") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := a.ask("GET", "/api/events", "", key); w.Code != 200 {
		t.Fatal("the answer said the key still works")
	}
	w = a.ask("POST", "/api/keys", `{"name":"b"}`, mainKey)
	if w.Code != 500 || codeOf(w) != "key_create_failed" || strings.Contains(w.Body.String(), `"key"`) || len(a.keys.current()) != 1 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	a.keys.write = real
	if w := a.ask("DELETE", "/api/keys/"+id, "", mainKey); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if a.keys.valid(key) || within(t, dir).keys.valid(key) {
		t.Fatal("a deleted key works")
	}
}

func TestAReadOnlyFolderRefusesTheDelete(t *testing.T) {
	notRoot(t)
	dir := t.TempDir()
	a := within(t, dir)
	id, key, _ := a.keys.create("phone")
	folder, path := filepath.Join(dir, "backups"), filepath.Join(dir, "backups", keyFile)
	os.Chmod(path, 0o400)
	os.Chmod(folder, 0o500)
	defer os.Chmod(folder, 0o700)
	if w := a.ask("DELETE", "/api/keys/"+id, "", mainKey); w.Code != 500 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	os.Chmod(path, 0o600)
	if w := a.ask("DELETE", "/api/keys/"+id, "", mainKey); w.Code != 200 {
		t.Fatalf("a file that can be written in a closed folder: %d %s", w.Code, w.Body)
	}
	if within(t, dir).keys.valid(key) {
		t.Fatal("the deleted key came back")
	}
}

func TestALastUseNeverBringsADeletedKeyBack(t *testing.T) {
	for i := range 50 {
		dir := filepath.Join(t.TempDir(), strconv.Itoa(i))
		a := within(t, dir)
		id, key, err := a.keys.create("phone")
		if err != nil {
			t.Fatal(err)
		}
		if !a.keys.valid(key) {
			t.Fatal("a new key is refused")
		}
		if err := a.keys.delete(id); err != nil {
			t.Fatal(err)
		}
		a.tasks.wait(t.Context())
		if within(t, dir).keys.valid(key) {
			t.Fatalf("round %d: a deleted key came back", i)
		}
	}
}

func TestParallelKeyChangesKeepAValidFile(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			id, key, err := a.keys.create("short")
			if err != nil {
				t.Error(err)
				return
			}
			a.keys.mu.Lock()
			a.keys.usedSaved = time.Time{}
			a.keys.mu.Unlock()
			a.keys.valid(key)
			if err := a.keys.delete(id); err != nil {
				t.Error(err)
			}
		})
	}
	for range 5 {
		wg.Go(func() { a.keys.create("kept") })
	}
	wg.Wait()
	a.tasks.wait(t.Context())
	var stored []apiKey
	data, _ := os.ReadFile(filepath.Join(dir, "backups", keyFile))
	if err := json.Unmarshal(data, &stored); err != nil || len(stored) != 5 || len(within(t, dir).keys.current()) != 5 {
		t.Fatalf("%v, %d keys", err, len(stored))
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "backups", "*.tmp*")); len(left) != 0 {
		t.Fatal(left)
	}
}

func TestBrokenJSONIsKeptAside(t *testing.T) {
	for _, text := range []string{"{not json", "", `{"id":"x"}`, `[{"id":5}]`} {
		dir := t.TempDir()
		path := filepath.Join(dir, "backups", keyFile)
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o600)
		a := within(t, dir)
		aside, _ := filepath.Glob(path + ".corrupt-*")
		if len(aside) != 1 || !strings.Contains(messages(a), "not valid JSON") {
			t.Fatalf("%q: %v %s", text, aside, messages(a))
		}
		if _, _, err := a.keys.create("new"); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(aside[0]); string(b) != text {
			t.Fatalf("%q became %q", text, b)
		}
		os.WriteFile(path, []byte("{again"), 0o600)
		within(t, dir)
		if b, _ := os.ReadFile(aside[0]); string(b) != text {
			t.Fatal("an older copy was replaced")
		}
	}
}

func TestBrokenJSONThatCannotBeMovedIsNotOverwritten(t *testing.T) {
	notRoot(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "backups", keyFile)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("{not json"), 0o600)
	os.Chmod(filepath.Dir(path), 0o500)
	defer os.Chmod(filepath.Dir(path), 0o700)
	a := within(t, dir)
	if w := a.ask("POST", "/api/keys", `{"name":"x"}`, mainKey); w.Code != 503 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if b, _ := os.ReadFile(path); string(b) != "{not json" {
		t.Fatalf("%q", b)
	}
}

func TestTheKeyFileStaysPrivateAndFollowsALink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backups", keyFile)
	target := filepath.Join(dir, "elsewhere.json")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(target, []byte("[]"), 0o644)
	os.Symlink(target, path)
	a := within(t, dir)
	if _, _, err := a.keys.create("phone"); err != nil {
		t.Fatal(err)
	}
	if link, err := os.Readlink(path); err != nil || link != target {
		t.Fatalf("the link is gone: %v", err)
	}
	if info, _ := os.Stat(target); info.Mode().Perm() != 0o600 || info.Size() < 10 {
		t.Fatalf("%v %d", info.Mode(), info.Size())
	}
}

func TestOverwritingInPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	os.WriteFile(path, []byte("a much longer old text"), 0o644)
	if err := overwriteKeyFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	if b, _ := os.ReadFile(path); string(b) != "new" || info.Mode().Perm() != fileio.SecretMode {
		t.Fatalf("%q %v", b, info.Mode())
	}
}

func TestTheKeyFileCannotOutgrowTheReader(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir, "TMA_MAX_BODY_MB=64")
	if w := a.ask("POST", "/api/keys", `{"name":"`+strings.Repeat("<", maxKeyFile/6)+`"}`, mainKey); w.Code != 500 || codeOf(w) != "key_create_failed" {
		t.Fatalf("%d", w.Code)
	}
	if _, _, err := a.keys.create(strings.Repeat("<", maxKeyFile/6-200)); err != nil {
		t.Fatal(err)
	}
	if b := within(t, dir); b.keys.broken != nil || len(b.keys.current()) != 1 {
		t.Fatal(b.keys.broken)
	}
}

func TestKeysAreNeverShownAgain(t *testing.T) {
	dir := t.TempDir()
	a := within(t, dir, "TMA_DEBUG=true")
	id, key, _ := a.keys.create("phone")
	var seen strings.Builder
	for _, r := range a.routes {
		seen.WriteString(a.ask(r.method, example(r.path), "{}", key).Body.String())
		seen.WriteString(a.ask(r.method, example(r.path), "{}", mainKey+"x").Body.String())
	}
	seen.WriteString(a.ask("GET", "/api/keys", "", mainKey).Body.String())
	a.ask("DELETE", "/api/keys/"+id, "", mainKey)
	a.tasks.wait(t.Context())
	data, _ := os.ReadFile(filepath.Join(dir, "backups", keyFile))
	text := seen.String() + a.out.String() + messages(a) + string(data)
	for _, secret := range []string{key, hashKey(key), mainKey, hashKey(mainKey)} {
		if strings.Contains(text, secret) {
			t.Fatal("a key or its hash is in an answer, the log, the events or the file")
		}
	}
}
