package settings

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func TestEveryRecordedFileConvertsWithTheSameSettings(t *testing.T) {
	g := loadGolden(t)
	old := newChannelID
	newChannelID = func() string { return "ch_fixed00" }
	defer func() { newChannelID = old }()
	converted, kept, blank := 0, 0, 0
	for _, c := range g.Cases {
		s := newStore(t, nil, c.Key)
		os.WriteFile(s.Path, []byte(c.Input), 0o600)
		before, unreadable := s.LoadState()
		done, err := s.Convert()
		now := content(t, s.Path)
		if !done {
			if now != c.Input {
				t.Errorf("%s: not converted, but changed", c.Name)
			}
			if (unreadable != "" || map[string]bool{"edge-36": true, "edge-56": true, "edge-58": true, "edge-59": true}[c.Name]) != (err != nil) {
				t.Errorf("%s: unreadable %q, %v", c.Name, unreadable, err)
			}
			if err != nil {
				kept++
			} else {
				blank++
			}
			continue
		}
		converted++
		again := &Store{Path: s.Path, Env: s.Env, Secrets: s.Secrets}
		after, bad := again.LoadState()
		if bad != "" || pyJSON(after) != pyJSON(before) {
			t.Errorf("%s: %s\n got %s\nwant %s", c.Name, bad, firstDiff(pyJSON(after), pyJSON(before)), firstDiff(pyJSON(before), pyJSON(after)))
		}
		if content(t, s.Path+ownfile.BackupSuffix) != c.Input {
			t.Errorf("%s: the backup differs", c.Name)
		}
	}
	t.Logf("%d converted, %d nobody can read, %d empty or JSON already", converted, kept, blank)
	if converted < 60 || kept < 10 {
		t.Error("too few")
	}
}

func TestAFileThatCannotBeConvertedStays(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	const text = "password_hash: x\nsession_epoch: 4 # mine\n"
	for _, withLock := range []bool{false, true} {
		s := jsonStore(t, text)
		if withLock {
			os.WriteFile(s.Path+".lock", nil, 0o600)
		}
		dir := filepath.Dir(s.Path)
		os.Chmod(dir, 0o500)
		done, err := s.Convert()
		saved := s.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}})
		v, _ := s.Load().Get("session_epoch")
		os.Chmod(dir, 0o700)
		if done || err == nil || saved == nil || v != int64(4) || content(t, s.Path) != text {
			t.Errorf("lock file %v: %v %v %v %v %s", withLock, done, err, saved, v, content(t, s.Path))
		}
		if done, err := s.Convert(); !done || err != nil {
			t.Errorf("lock file %v: not converted once the folder can be written: %v", withLock, err)
		}
	}
}

func TestAMountedFileIsConvertedInPlace(t *testing.T) {
	if exec.Command("unshare", "-rm", "true").Run() != nil {
		t.Skip("no mounts in a namespace of its own here")
	}
	if os.Getenv("TM_MOUNTED") == "" {
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.yml")
		os.WriteFile(outside, []byte(inUse), 0o600)
		os.WriteFile(filepath.Join(dir, "manager.yml"), nil, 0o600)
		cmd := exec.Command("unshare", "-rm", "sh", "-c", `mount --bind "$1" "$2/manager.yml" && exec "$3" -test.run '^TestAMountedFileIsConvertedInPlace$' -test.v`, "sh", outside, dir, os.Args[0])
		cmd.Env = append(os.Environ(), "TM_MOUNTED="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if b := content(t, outside); !strings.HasPrefix(b, "{\n") {
			t.Errorf("the mounted file is %s", b)
		}
		if b := content(t, filepath.Join(dir, "manager.yml.before-json")); b != inUse {
			t.Errorf("the backup is %s", b)
		}
		return
	}
	s := newStore(t, nil, testKey)
	s.Path = filepath.Join(os.Getenv("TM_MOUNTED"), "manager.yml")
	s.Watch = &Watch{}
	before := pyJSON(s.Load())
	if done, err := s.Convert(); !done || err != nil {
		t.Fatal(done, err)
	}
	if _, bad := s.LoadState(); bad != "" || pyJSON(s.Load()) != before {
		t.Error("other settings", bad)
	}
}

func TestAFullDiskKeepsTheOldFile(t *testing.T) {
	if exec.Command("unshare", "-rm", "true").Run() != nil {
		t.Skip("no mounts in a namespace of its own here")
	}
	if os.Getenv("TM_FULL") == "" {
		dir := t.TempDir()
		cmd := exec.Command("unshare", "-rm", "sh", "-c", `mount -t tmpfs -o size=12k none "$1" && exec "$2" -test.run '^TestAFullDiskKeepsTheOldFile$' -test.v`, "sh", dir, os.Args[0])
		cmd.Env = append(os.Environ(), "TM_FULL="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	s := newStore(t, nil, testKey)
	s.Path = filepath.Join(os.Getenv("TM_FULL"), "manager.yml")
	os.WriteFile(s.Path, []byte(inUse), 0o600)
	os.WriteFile(s.Path+".fill", make([]byte, 1<<20), 0o600)
	if done, err := s.Convert(); done || err == nil {
		t.Errorf("%v %v", done, err)
	}
	if content(t, s.Path) != inUse {
		t.Error("the file changed")
	}
	left, _ := filepath.Glob(s.Path + ".before-json*")
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if _, bad := s.LoadState(); bad != "" {
		t.Error(bad)
	}
}

func TestAChannelWithoutAnIDDoesNotStopTheConversion(t *testing.T) {
	s := jsonStore(t, "notification_channels: [{kind: ntfy, url: 'http://n'}]\n")
	if done, err := s.Convert(); !done || err != nil {
		t.Fatal(done, err)
	}
	if list, _ := s.Load().Get("notification_channels"); len(list.([]any)) != 1 {
		t.Error(list)
	}
}

func TestWithoutACopyOfTheOldFileItStaysYAML(t *testing.T) {
	s := jsonStore(t, inUse)
	for n := range 100 {
		name := s.Path + ownfile.BackupSuffix
		if n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		os.Mkdir(name, 0o700)
	}
	if done, err := s.Convert(); done || err == nil || content(t, s.Path) != inUse {
		t.Errorf("%v %v", done, err)
	}
	if err := s.Update(yamlrt.Map{{Key: "default_theme", Value: "light"}}); err != nil {
		t.Errorf("a save without a free name: %v", err)
	}
	v, _ := s.Load().Get("default_theme")
	if text := content(t, s.Path); v != "light" || strings.HasPrefix(text, "{") {
		t.Errorf("theme %v in %.60q", v, text)
	}
}

func TestALockFileThatIsALinkStopsTheConversion(t *testing.T) {
	s := jsonStore(t, inUse)
	victim := filepath.Join(t.TempDir(), "victim")
	os.WriteFile(victim, []byte("keep"), 0o600)
	os.Symlink(victim, s.Path+".lock")
	if done, err := s.Convert(); done || err == nil {
		t.Errorf("%v %v", done, err)
	}
	copies, _ := filepath.Glob(s.Path + ownfile.BackupSuffix + "*")
	if content(t, s.Path) != inUse || content(t, victim) != "keep" || len(copies) != 0 {
		t.Errorf("changed without the lock: %v", copies)
	}
	os.Remove(s.Path + ".lock")
	if done, err := s.Convert(); !done || err != nil {
		t.Errorf("with the lock: %v %v", done, err)
	}
}

func TestSettingsV1CouldNotReadBackStayYAML(t *testing.T) {
	for name, text := range map[string]string{
		"over the read limit": "password_hash: x\nnote: " + strings.Repeat("\u00e9", 3<<20) + "\n",
		"a long key":          "password_hash: x\ndisabled_routes:\n  ? " + strings.Repeat("r", 1100) + "\n  : {rule: a}\n",
	} {
		s := jsonStore(t, text)
		if done, err := s.Convert(); done || err == nil {
			t.Errorf("%s: %v %v", name, done, err)
		}
		copies, _ := filepath.Glob(s.Path + ownfile.BackupSuffix + "*")
		if content(t, s.Path) != text || len(copies) != 0 {
			t.Errorf("%s: the file changed, copies %v", name, copies)
		}
		s.forget()
		if v, _ := s.Load().Get("password_hash"); v != "x" {
			t.Errorf("%s: password_hash %v", name, v)
		}
	}
}
