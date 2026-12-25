package fileio

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/pypath"
)

func resolved(t *testing.T, path string) *Place {
	t.Helper()
	p, err := Resolve(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestResolveFindsWhatRealpathFinds(t *testing.T) {
	raw, err := os.ReadFile("../pypath/testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Tree  [][]string `json:"tree"`
		Cases []struct {
			Query string `json:"query"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	root := tree(t)
	for _, e := range v.Tree {
		p := filepath.Join(root, e[1])
		switch e[0] {
		case "dir":
			os.Mkdir(p, 0o755)
		case "file":
			os.WriteFile(p, nil, 0o644)
		default:
			os.Symlink(strings.ReplaceAll(e[2], "<R>", root), p)
		}
	}
	found := 0
	for _, c := range v.Cases {
		path := root + "/" + c.Query
		p, err := Resolve(path)
		if err != nil {
			if _, statErr := os.Stat(path); statErr == nil && !errors.Is(err, syscall.EISDIR) {
				t.Errorf("%s: %v", c.Query, err)
			}
			continue
		}
		found++
		if want := pypath.Realpath(path); p.Real != want {
			t.Errorf("%s: %q, want %q", c.Query, p.Real, want)
		}
		p.Close()
	}
	if found < 10 {
		t.Errorf("only %d paths were found", found)
	}
	t.Chdir(root)
	os.WriteFile("here.yml", nil, 0o644)
	if p := resolved(t, "here.yml"); p.Real != root+"/here.yml" || !p.Exists {
		t.Errorf("%+v", p)
	}
}

func TestResolveListsTheLinksOfTheNameOnly(t *testing.T) {
	root := tree(t, "real/config/plain.yml", "far/away/x.yml", "mounted -> <R>/real", "real/config/x.yml -> ../links/one", "real/links/one -> <R>/folder/x.yml",
		"folder -> far/away", "real/config/new.yml -> ../nothing.yml", "real/config/lost.yml -> /nowhere/x.yml", "real/config/loop.yml -> loop.yml")
	links := func(name string, fails error) (out []string, p *Place) {
		p, err := Resolve(root + "/mounted/config/" + name)
		if !errors.Is(err, fails) {
			t.Fatalf("%s: %v", name, err)
		}
		t.Cleanup(p.Close)
		for _, l := range p.Links {
			if l.UID != os.Getuid() {
				t.Errorf("%s: owner %d", l.Path, l.UID)
			}
			out = append(out, strings.TrimPrefix(l.Path, root))
		}
		return out, p
	}
	for name, want := range map[string]string{"plain.yml": "", "missing.yml": "", "x.yml": "/real/config/x.yml /real/links/one /folder", "new.yml": "/real/config/new.yml"} {
		got, p := links(name, nil)
		if strings.Join(got, " ") != want || p.Folder != root+"/real/config" {
			t.Errorf("%s: %q in %s, want %q", name, got, p.Folder, want)
		}
		if exists := name == "plain.yml" || name == "x.yml"; p.Exists != exists {
			t.Errorf("%s: exists %v", name, p.Exists)
		}
	}
	if got, _ := links("lost.yml", os.ErrNotExist); len(got) != 1 {
		t.Errorf("%q", got)
	}
	links("loop.yml", syscall.ELOOP)
}

func TestAPlaceStaysTheSameWhenNamesAreExchanged(t *testing.T) {
	root := tree(t, "config/x.yml", "config/y.yml", "secret/x.yml", "secret/y.yml")
	os.Chmod(root+"/secret/x.yml", 0o604)
	p := resolved(t, root+"/config/x.yml")
	os.Remove(root + "/config/x.yml")
	os.Symlink(root+"/secret/x.yml", root+"/config/x.yml")
	if c, err := p.Read(1 << 20); !errors.Is(err, syscall.ELOOP) || !strings.Contains(err.Error(), root+"/config/x.yml") {
		t.Errorf("read %v, %v", c, err)
	}
	if err := p.Write([]byte("new"), Options{KeepOwner: true}); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Lstat(root + "/config/x.yml")
	if content(t, root+"/secret/x.yml") != "secret/x.yml" || content(t, root+"/config/x.yml") != "new" || st.Mode() != 0o644 {
		t.Errorf("%q, %v", content(t, root+"/secret/x.yml"), st.Mode())
	}

	q := resolved(t, root+"/config/y.yml")
	os.Rename(root+"/config", root+"/moved")
	os.Symlink(root+"/secret", root+"/config")
	if c, err := q.Read(1 << 20); err != nil || string(c.Data) != "config/y.yml" {
		t.Errorf("%v %v", c, err)
	}
	if err := q.Write([]byte("new"), Options{}); err != nil {
		t.Fatal(err)
	}
	if content(t, root+"/secret/y.yml") != "secret/y.yml" || content(t, root+"/moved/y.yml") != "new" {
		t.Error("the write followed the new folder")
	}
}

func TestWritesInPlaceNeverFollowALink(t *testing.T) {
	defer func() { renameFile = os.Rename }()
	for name, reason := range map[string]error{"mounted file": syscall.EBUSY, "no permission": syscall.EPERM, "read-only": syscall.EROFS} {
		root := tree(t, "config/x.yml", "secret/x.yml")
		p := resolved(t, root+"/config/x.yml")
		renameFile = func(string, string) error {
			os.Remove(root + "/config/x.yml")
			os.Symlink(root+"/secret/x.yml", root+"/config/x.yml")
			return &os.LinkError{Op: "rename", Err: reason}
		}
		if err := p.Write([]byte("new"), Options{Locked: true}); err == nil {
			t.Errorf("%s: written", name)
		}
		if content(t, root+"/secret/x.yml") != "secret/x.yml" {
			t.Errorf("%s: the file behind the link was changed", name)
		}
	}
}

func TestBackupOfWhatWasRead(t *testing.T) {
	root := tree(t, "config/x.yml", "secret/x.yml")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chmod(root+"/config/x.yml", 0o640)
	os.Chtimes(root+"/config/x.yml", at, at)
	c, err := resolved(t, root+"/config/x.yml").Read(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(root + "/config/x.yml")
	os.Symlink(root+"/secret/x.yml", root+"/config/x.yml")
	dest, err := c.BackupAt(root+"/backups", "x.yml", 0, nil, func() time.Time { return at })
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(dest)
	if content(t, dest) != "config/x.yml" || st.Mode().Perm() != 0o640 || !st.ModTime().Equal(at) || filepath.Base(dest) != "x.yml.20260102_030405.bak" {
		t.Errorf("%s %q %v %v", dest, content(t, dest), st.Mode(), st.ModTime())
	}
	if _, err := resolved(t, root+"/config/../secret/x.yml").Read(3); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%v", err)
	}
}

func TestRefusedPlacesAreNeitherWrittenNorSaved(t *testing.T) {
	root := tree(t, "own/manager.yml", "config/x.yml -> <R>/own/manager.yml", "config/y.yml -> <R>/config/z.yml", "config/z.yml")
	own := func(real string) bool { return real == root+"/own/manager.yml" }
	if err := WriteThroughIf(root+"/config/x.yml", []byte("new"), own, nil); !errors.Is(err, ErrRefused) {
		t.Errorf("%v", err)
	}
	if _, err := CreateBackupIf(root+"/config/x.yml", own, root+"/backups", "x.yml", 0, nil, nil); !errors.Is(err, ErrRefused) {
		t.Errorf("%v", err)
	}
	if left, _ := os.ReadDir(root + "/backups"); len(left) != 0 || content(t, root+"/own/manager.yml") != "own/manager.yml" {
		t.Error("written")
	}
	if err := WriteThroughIf(root+"/config/y.yml", []byte("new"), own, nil); err != nil || content(t, root+"/config/z.yml") != "new" {
		t.Errorf("%v", err)
	}
	dest, err := CreateBackupIf(root+"/config/y.yml", own, root+"/backups", "y.yml", 0, nil, nil)
	if err != nil || content(t, dest) != "new" {
		t.Errorf("%v", err)
	}
	if dest, err := CreateBackupAt(root+"/config/none.yml", root+"/backups", "none.yml", 0, nil, nil); dest != "" || err != nil {
		t.Errorf("%q %v", dest, err)
	}
}
