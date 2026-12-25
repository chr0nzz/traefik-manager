package gitbackup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxDiffFiles = 300
	maxDiffSide  = 1 << 20
	maxDiffTotal = 8 << 20
	diffTimeout  = 60 * time.Second
	logCount     = 50
	maxReadFile  = 16 << 20
	maxReadTotal = 64 << 20
)

type Commit struct{ SHA, Time, Subject string }

type FileDiff struct{ Name, Status, Old, New string }

type Diff struct {
	Stat  string
	Files []FileDiff
	Cut   bool
}

var ErrNoCommit = errors.New("the commit is not in the repository")

var shaForm = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

func ValidSHA(sha string) bool { return shaForm.MatchString(sha) }

func (r *Runner) Commits(ctx context.Context, name string) []Commit {
	return r.log(ctx, name, logCount)
}

func (r *Runner) Last(ctx context.Context, name string) (Commit, bool) {
	list := r.log(ctx, name, 1)
	if len(list) == 0 {
		return Commit{}, false
	}
	return list[0], true
}

func (r *Runner) log(ctx context.Context, name string, n int) []Commit {
	if !r.Exists(name) {
		return nil
	}
	defer r.readLock(ctx)()
	gd := r.openToRead(name)
	if gd == nil {
		return nil
	}
	defer gd.close()
	res := r.git(ctx, call{repo: gd, args: []string{"log", "--no-show-signature", "-z", "--format=%H|%ci|%s", "-" + strconv.Itoa(n)}})
	if res.code != 0 {
		return nil
	}
	var out []Commit
	for _, line := range strings.Split(pyText(res.out), "\x00") {
		parts := strings.SplitN(strings.TrimPrefix(line, "\n"), "|", 3)
		if len(parts) == 3 && len(parts[0]) >= 8 {
			out = append(out, Commit{SHA: parts[0], Time: pyStrip(parts[1]), Subject: pyStrip(parts[2])})
		}
	}
	return out
}

func (r *Runner) Diff(ctx context.Context, name, sha string) Diff {
	out := Diff{}
	if !ValidSHA(sha) || !r.Exists(name) {
		return out
	}
	defer r.readLock(ctx)()
	gd := r.openToRead(name)
	if gd == nil {
		return out
	}
	defer gd.close()
	ctx, cancel := context.WithTimeout(ctx, diffTimeout)
	defer cancel()
	stat := r.git(ctx, call{repo: gd, args: []string{"show", "--no-show-signature", "--no-ext-diff", "--no-textconv", "--stat", "--format=", sha}, max: maxDiffSide})
	out.Stat, out.Cut = pyStrip(pyText(stat.out)), stat.cut
	raw := r.git(ctx, call{repo: gd, args: []string{"diff-tree", "--no-commit-id", "--no-ext-diff", "-r", "-z", "--no-renames", "--raw", "--no-abbrev", sha}, max: maxDiffTotal})
	if raw.code != 0 && !raw.cut {
		return out
	}
	out.Cut = out.Cut || raw.cut
	items := strings.Split(string(raw.out), "\x00")
	type change struct{ name, status, old, new string }
	var changes []change
	for i := 0; i+1 < len(items); i += 2 {
		f := strings.Fields(strings.TrimPrefix(items[i], ":"))
		if len(f) != 5 {
			break
		}
		if len(changes) == maxDiffFiles {
			out.Cut = true
			break
		}
		changes = append(changes, change{pyText([]byte(items[i+1])), f[4], f[2], f[3]})
	}
	var want []string
	for _, c := range changes {
		want = append(want, c.new, c.old)
	}
	blobs, cut := r.blobs(ctx, gd, want)
	out.Cut = out.Cut || cut
	for _, c := range changes {
		out.Files = append(out.Files, FileDiff{Name: c.name, Status: c.status, Old: blobs[c.old], New: blobs[c.new]})
	}
	return out
}

func (r *Runner) blobs(ctx context.Context, gd *clone, ids []string) (map[string]string, bool) {
	raw, cut := r.rawBlobs(ctx, gd, ids, maxDiffSide, maxDiffTotal)
	out := make(map[string]string, len(raw))
	for id, data := range raw {
		out[id] = pyStrip(pyText(data))
	}
	return out, cut
}

func (r *Runner) Read(ctx context.Context, name, sha string, want func(path string) bool) (map[string][]byte, error) {
	if !ValidSHA(sha) || !r.Exists(name) {
		return nil, ErrNoCommit
	}
	defer r.readLock(ctx)()
	gd := r.openToRead(name)
	if gd == nil {
		return nil, ErrNoCommit
	}
	defer gd.close()
	ctx, cancel := context.WithTimeout(ctx, diffTimeout)
	defer cancel()
	commit := r.commitOf(ctx, gd, sha)
	if commit == "" {
		return nil, ErrNoCommit
	}
	tree, failure := r.tree(ctx, gd, commit)
	if failure != nil {
		return nil, failure
	}
	files := map[string]string{}
	var ids []string
	for path, e := range tree {
		if strings.HasPrefix(e.mode, "100") && want(path) {
			files[path] = e.sha
			ids = append(ids, e.sha)
		}
	}
	data, _ := r.rawBlobs(ctx, gd, ids, maxReadFile, maxReadTotal)
	out := make(map[string][]byte, len(files))
	for path, id := range files {
		content, ok := data[id]
		if !ok {
			return nil, errors.New(path + " is too large or cannot be read from the commit")
		}
		out[path] = content
	}
	return out, nil
}

func (r *Runner) rawBlobs(ctx context.Context, gd *clone, ids []string, each, all int) (map[string][]byte, bool) {
	out := map[string][]byte{}
	var ask []string
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] && strings.Trim(id, "0") != "" {
			seen[id] = true
			ask = append(ask, id)
		}
	}
	if len(ask) == 0 {
		return out, false
	}
	sizes := r.git(ctx, call{repo: gd, stdin: []byte(strings.Join(ask, "\n") + "\n"), args: []string{"cat-file", "--batch-check=%(objecttype) %(objectsize) %(objectname)"}})
	cut, total := false, 0
	var get []string
	for _, line := range strings.Split(string(sizes.out), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[0] != "blob" {
			continue
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || n > each || total+n > all {
			cut = true
			continue
		}
		total += n
		get = append(get, f[2])
	}
	if len(get) == 0 {
		return out, cut
	}
	res := r.git(ctx, call{repo: gd, stdin: []byte(strings.Join(get, "\n") + "\n"), args: []string{"cat-file", "--batch=%(objectname) %(objectsize)"}, max: all + 1<<20})
	rest := res.out
	for len(rest) > 0 {
		head, tail, ok := bytes.Cut(rest, []byte("\n"))
		f := strings.Fields(string(head))
		if !ok || len(f) != 2 {
			break
		}
		n, err := strconv.Atoi(f[1])
		if err != nil || n < 0 || n+1 > len(tail) {
			break
		}
		out[f[0]] = tail[:n]
		rest = tail[n+1:]
	}
	return out, cut || res.code != 0
}

func (r *Runner) Test(ctx context.Context, rem Remote) error {
	rem.URL = strings.TrimSpace(rem.URL)
	if !ValidURL(rem.URL) {
		return &Failure{Step: StepInit, Reason: BadScheme}
	}
	dir, err := os.MkdirTemp("", "tm-git-test-")
	if err != nil {
		return &Failure{Step: StepInit, Detail: err.Error()}
	}
	defer os.RemoveAll(dir)
	rt, ok := r.direct(ctx, rem.URL, nil)
	if !ok {
		return &Failure{Step: StepInit, Reason: BadAddress}
	}
	res := r.git(ctx, call{cwd: dir, remote: &rem, config: rt.config, args: []string{"ls-remote", "--quiet", "--", rem.URL}})
	if res.code == 0 || res.cut {
		return nil
	}
	f := failed(StepPush, res)
	f.Detail = Redact(f.Detail, rem.Token, rem.URL)
	return f
}
