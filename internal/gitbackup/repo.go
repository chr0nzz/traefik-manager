package gitbackup

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	DynamicDir = "dynamic"
	StaticDir  = "static"
	HostRepo   = "git-repo"

	remoteName = "origin"
	fetchedRef = "refs/tm/fetched"
	pushIndex  = "tm-push.index"
	gcTimeout  = 2 * time.Minute

	modeFile = "100644"
	modeExec = "100755"
	modeLink = "120000"
	modeTree = "040000"
)

type Step string

const (
	StepInit   Step = "init"
	StepCommit Step = "commit"
	StepPush   Step = "push"
)

type Reason string

const (
	BadScheme  Reason = "scheme"
	BadAddress Reason = "address"
	BadBranch  Reason = "branch"
	TimedOut   Reason = "timeout"
)

type Failure struct {
	Step   Step
	Reason Reason
	Detail string
}

func (f *Failure) Error() string {
	if f.Detail != "" {
		return f.Detail
	}
	return string(f.Reason)
}

type File struct {
	Path string
	Data []byte
	Exec *bool
}

type FileSet struct {
	Files []File
	Keep  []string
	Left  func(path string, why LeftOut)
}

type LeftOut int

const (
	LeftName LeftOut = iota
	LeftIgnored
)

func (s FileSet) left(path string, why LeftOut) {
	if s.Left != nil {
		s.Left(path, why)
	}
}

type Change struct {
	Message string
	Files   func(ctx context.Context) (FileSet, error)
}

func AgentRepo(id string) string { return "git-agent-" + keepRunes(id, "-") }

func (r *Runner) Dir(name string) string { return filepath.Join(r.BackupDir, name) }

func knownRepo(name string) bool {
	rest, agent := strings.CutPrefix(name, "git-agent-")
	return name == HostRepo || (agent && rest != "" && rest == keepRunes(rest, "-"))
}

func (r *Runner) Exists(name string) bool {
	c := r.openToRead(name)
	defer c.close()
	return c != nil
}

func (r *Runner) Reset(ctx context.Context, name string) error {
	if !knownRepo(name) {
		return errors.New("unknown git repository folder")
	}
	ctx, cancel := context.WithTimeout(ctx, resetWait)
	defer cancel()
	if _, err := os.Lstat(r.Dir(name)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	unlock, err := r.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return os.RemoveAll(r.Dir(name))
}

func (r *Runner) ensure(ctx context.Context, name string, c *clone, why error, rem Remote) (*clone, error) {
	if c != nil && r.git(ctx, call{repo: c, args: []string{"rev-parse", "--git-dir"}}).code != 0 {
		c.close()
		c = nil
	}
	if c == nil {
		var err error
		if c, err = r.create(ctx, name, why); err != nil {
			return nil, err
		}
	}
	if err := r.setRemote(ctx, c, rem); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (r *Runner) setRemote(ctx context.Context, c *clone, rem Remote) error {
	if err := r.privateConfig(c); err != nil {
		return err
	}
	have := r.git(ctx, call{repo: c, args: []string{"config", "--local", "--get-all", "remote." + remoteName + ".url"}})
	if have.code == 0 && string(have.out) == rem.URL+"\n" {
		return nil
	}
	args := []string{"remote", "set-url", "--", remoteName, rem.URL}
	if have.code != 0 {
		args = []string{"remote", "add", "--", remoteName, rem.URL}
	}
	if res := r.git(ctx, call{repo: c, args: args}); res.code != 0 {
		return errors.New(res.err)
	}
	return nil
}

func (r *Runner) Push(ctx context.Context, name string, rem Remote, ch Change) Outcome {
	changed, err := r.push(ctx, name, rem, ch)
	var f *Failure
	if errors.As(err, &f) {
		f.Detail = Redact(f.Detail, rem.Token, rem.URL)
	}
	return Outcome{Changed: changed, Err: err}
}

func failed(step Step, res result) *Failure {
	if res.timeout {
		return &Failure{Step: step, Reason: TimedOut, Detail: "git did not finish in time"}
	}
	return &Failure{Step: step, Detail: res.err}
}

func (r *Runner) push(ctx context.Context, name string, rem Remote, ch Change) (bool, error) {
	if !ValidURL(rem.URL) {
		return false, &Failure{Step: StepInit, Reason: BadScheme}
	}
	if !knownRepo(name) {
		return false, &Failure{Step: StepInit, Detail: "unknown git repository folder"}
	}
	rem.URL = strings.TrimSpace(rem.URL)
	ref, ok := rem.ref()
	if !ok {
		return false, &Failure{Step: StepInit, Reason: BadBranch, Detail: "the branch name cannot be used in a git repository"}
	}
	unlock, err := r.lock(ctx)
	if err != nil {
		return false, &Failure{Step: StepInit, Detail: err.Error()}
	}
	defer unlock()
	have, why := r.open(name)
	rt, ok := r.route(ctx, rem.URL, have)
	if !ok {
		have.close()
		return false, &Failure{Step: StepInit, Reason: BadAddress}
	}
	gd, err := r.ensure(ctx, name, have, why, rem)
	if err != nil {
		return false, &Failure{Step: StepInit, Detail: err.Error()}
	}
	defer gd.close()
	var last *Failure
	for attempt := 0; attempt < 2; attempt++ {
		fetched := r.git(ctx, call{repo: gd, remote: &rem, config: rt.config, env: rt.env,
			args: []string{"fetch", "--no-tags", "--no-recurse-submodules", remoteName, "+" + ref + ":" + fetchedRef}})
		if fetched.timeout {
			return false, failed(StepPush, fetched)
		}
		if last != nil && fetched.code != 0 {
			return false, last
		}
		start := "HEAD"
		if fetched.code == 0 {
			start = fetchedRef
		}
		base := r.commitOf(ctx, gd, start)
		commit, err := r.commit(ctx, gd, base, ch)
		if err != nil {
			return false, err
		}
		if commit == "" {
			if fetched.code == 0 {
				if base != r.commitOf(ctx, gd, "HEAD") {
					r.git(ctx, call{repo: gd, args: []string{"update-ref", "--create-reflog", "-m", "reset: moving to " + fetchedRef, "HEAD", base}})
				}
				return false, nil
			}
			if base == "" {
				return false, nil
			}
		} else if res := r.git(ctx, call{repo: gd, args: []string{"update-ref", "--create-reflog", "-m", "commit: " + subject(ch.Message), "HEAD", commit}}); res.code != 0 {
			return false, failed(StepCommit, res)
		}
		sent := r.git(ctx, call{repo: gd, remote: &rem, config: rt.config, env: rt.env,
			args: []string{"push", "--no-follow-tags", "--recurse-submodules=no", remoteName, "HEAD:" + ref}})
		if sent.code == 0 {
			r.git(ctx, call{repo: gd, config: []string{"gc.autoDetach=false", "gc.auto=6700"}, args: []string{"gc", "--auto", "--quiet"}, timeout: gcTimeout})
			return commit != "" || !strings.Contains(sent.err, "Everything up-to-date"), nil
		}
		last = failed(StepPush, sent)
		if sent.timeout {
			return false, last
		}
	}
	return false, last
}

func subject(msg string) string {
	s, _, _ := strings.Cut(cleanMessage(msg), "\n")
	return s
}

func (r *Runner) commitOf(ctx context.Context, gd *clone, rev string) string {
	res := r.git(ctx, call{repo: gd, args: []string{"rev-parse", "--verify", "--quiet", rev + "^{commit}"}})
	if res.code != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.out))
}

type entry struct{ mode, sha string }

func (r *Runner) tree(ctx context.Context, gd *clone, base string) (map[string]entry, *Failure) {
	out := map[string]entry{}
	if base == "" {
		return out, nil
	}
	res := r.git(ctx, call{repo: gd, args: []string{"ls-tree", "-r", "-t", "-z", "--full-tree", base}})
	if res.code != 0 || res.cut {
		if res.cut {
			res.err = "the backup repository holds too many files"
		}
		return nil, failed(StepCommit, res)
	}
	for _, item := range strings.Split(string(res.out), "\x00") {
		meta, name, ok := strings.Cut(item, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 {
			out[name] = entry{f[0], f[2]}
		}
	}
	return out, nil
}

func blobID(data []byte, like string) string {
	head := []byte("blob " + strconv.Itoa(len(data)) + "\x00")
	if len(like) == sha256.Size*2 {
		sum := sha256.Sum256(append(head, data...))
		return hex.EncodeToString(sum[:])
	}
	sum := sha1.Sum(append(head, data...))
	return hex.EncodeToString(sum[:])
}

func parents(p string) []string {
	var out []string
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		out = append([]string{d}, out...)
	}
	return out
}

func SafePath(p string) bool {
	parts := strings.Split(p, "/")
	if len(parts) < 2 || (parts[0] != DynamicDir && parts[0] != StaticDir) {
		return false
	}
	for _, s := range parts {
		low := strings.ToLower(s)
		if s == "" || s == "." || s == ".." || low == ".git" || strings.HasPrefix(low, "git~") || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return true
}

func (r *Runner) commit(ctx context.Context, gd *clone, base string, ch Change) (string, error) {
	set, err := ch.Files(ctx)
	if err != nil {
		var f *Failure
		if errors.As(err, &f) {
			return "", f
		}
		return "", &Failure{Step: StepCommit, Detail: err.Error()}
	}
	have, fail := r.tree(ctx, gd, base)
	if fail != nil {
		return "", fail
	}
	edits, fail := r.plan(ctx, gd, base, have, set)
	if fail != nil {
		return "", fail
	}
	if len(edits) == 0 {
		return "", nil
	}
	index := filepath.Join(held(gd.git), pushIndex)
	os.Remove(index)
	defer os.Remove(index)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(inChild(0), pushIndex)}
	if base != "" {
		if res := r.git(ctx, call{repo: gd, env: env, args: []string{"read-tree", base}}); res.code != 0 {
			return "", failed(StepCommit, res)
		}
	}
	var info bytes.Buffer
	for _, e := range edits {
		fmt.Fprintf(&info, "%s %s\t%s\x00", e.mode, e.sha, e.path)
	}
	if res := r.git(ctx, call{repo: gd, env: env, stdin: info.Bytes(), args: []string{"update-index", "-z", "--index-info"}}); res.code != 0 {
		return "", failed(StepCommit, res)
	}
	res := r.git(ctx, call{repo: gd, env: env, args: []string{"write-tree"}})
	if res.code != 0 {
		return "", failed(StepCommit, res)
	}
	args := []string{"commit-tree", strings.TrimSpace(string(res.out)), "-F", "-"}
	if base != "" {
		args = append(args, "-p", base)
	}
	msg := cleanMessage(ch.Message)
	if msg == "" {
		msg = "traefik-manager: backup"
	}
	res = r.git(ctx, call{repo: gd, stdin: []byte(msg + "\n"), args: args})
	if res.code != 0 {
		return "", failed(StepCommit, res)
	}
	return strings.TrimSpace(string(res.out)), nil
}

type edit struct{ mode, sha, path string }

func (r *Runner) plan(ctx context.Context, gd *clone, base string, have map[string]entry, set FileSet) ([]edit, *Failure) {
	files := map[string]File{}
	keep := map[string]bool{}
	for _, p := range set.Keep {
		keep[p] = true
	}
	var names []string
	dynamic := false
	for _, f := range set.Files {
		if !SafePath(f.Path) {
			r.warnf("Not pushing %s: the name cannot be used in a git repository", strconv.Quote(f.Path))
			set.left(f.Path, LeftName)
			continue
		}
		if _, dup := files[f.Path]; !dup {
			names = append(names, f.Path)
		}
		files[f.Path] = f
		dynamic = dynamic || strings.HasPrefix(f.Path, DynamicDir+"/")
	}
	sort.Strings(names)
	links := map[string]bool{}
	var fresh, changed []string
	for _, p := range names {
		for _, d := range parents(p) {
			e, ok := have[d]
			if ok && e.mode == modeLink {
				links[d] = true
				break
			}
			if ok && e.mode != modeTree {
				return nil, &Failure{Step: StepCommit, Detail: d + " is a file in the backup repository, not a folder"}
			}
		}
		e, ok := have[p]
		switch {
		case !ok:
			fresh = append(fresh, p)
		case e.mode == modeTree || (e.mode != modeFile && e.mode != modeExec && e.mode != modeLink):
			return nil, &Failure{Step: StepCommit, Detail: p + " is a folder in the backup repository, not a file"}
		case e.sha != blobID(files[p].Data, e.sha) || e.mode != fileMode(files[p], e.mode):
			changed = append(changed, p)
		}
	}
	ignored, fail := r.ignored(ctx, gd, have, links, fresh)
	if fail != nil {
		return nil, fail
	}
	for _, p := range fresh {
		if ignored[p] {
			set.left(p, LeftIgnored)
			continue
		}
		changed = append(changed, p)
	}
	sort.Strings(changed)
	zero := strings.Repeat("0", sha1.Size*2)
	for _, e := range have {
		zero = strings.Repeat("0", len(e.sha))
		break
	}
	var edits []edit
	for d := range links {
		edits = append(edits, edit{"0", zero, d})
	}
	if dynamic {
		gone, fail := r.gone(ctx, gd, base, have, files, keep, links)
		if fail != nil {
			return nil, fail
		}
		for _, p := range gone {
			edits = append(edits, edit{"0", zero, p})
		}
	}
	sort.Slice(edits, func(i, j int) bool { return edits[i].path < edits[j].path })
	for _, p := range changed {
		res := r.git(ctx, call{repo: gd, stdin: nonNil(files[p].Data), args: []string{"hash-object", "-w", "--stdin"}})
		if res.code != 0 {
			return nil, failed(StepCommit, res)
		}
		edits = append(edits, edit{fileMode(files[p], have[p].mode), strings.TrimSpace(string(res.out)), p})
	}
	return edits, nil
}

func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

func fileMode(f File, old string) string {
	if f.Exec == nil {
		if old == modeExec {
			return modeExec
		}
		return modeFile
	}
	if *f.Exec {
		return modeExec
	}
	return modeFile
}

func (r *Runner) gone(ctx context.Context, gd *clone, base string, have map[string]entry, files map[string]File, keep, links map[string]bool) ([]string, *Failure) {
	var extra []string
	for p, e := range have {
		if _, current := files[p]; current || keep[p] || links[p] || !strings.HasPrefix(p, DynamicDir+"/") || (e.mode != modeFile && e.mode != modeExec) {
			continue
		}
		extra = append(extra, p)
	}
	if len(extra) == 0 {
		return nil, nil
	}
	mine, fail := r.committedHere(ctx, gd)
	if fail != nil {
		return nil, fail
	}
	sort.Strings(extra)
	var out []string
	for _, p := range extra {
		if !mine[p] {
			continue
		}
		res := r.git(ctx, call{repo: gd, args: []string{"--literal-pathspecs", "log", "-1", "--format=%an%x00%ae", base, "--", p}})
		if res.timeout {
			return nil, failed(StepCommit, res)
		}
		if res.code == 0 && strings.TrimSpace(string(res.out)) == r.Author.Name+"\x00"+r.Author.Email {
			out = append(out, p)
		}
	}
	return out, nil
}

func (r *Runner) committedHere(ctx context.Context, gd *clone) (map[string]bool, *Failure) {
	out := map[string]bool{}
	res := r.git(ctx, call{repo: gd, args: []string{"log", "-g", "--root", "--no-renames", "--diff-filter=AM", "--name-only", "-z", "--format=%x01%gs", "HEAD"}})
	if res.timeout {
		return nil, failed(StepCommit, res)
	}
	if res.code != 0 || res.cut {
		return out, nil
	}
	local := false
	for _, item := range strings.Split(string(res.out), "\x00") {
		item = strings.TrimPrefix(item, "\n")
		if head, ok := strings.CutPrefix(item, "\x01"); ok {
			local = strings.HasPrefix(head, "commit: ") || strings.HasPrefix(head, "commit (")
			continue
		}
		if local && item != "" {
			out[item] = true
		}
	}
	return out, nil
}

func (r *Runner) ignored(ctx context.Context, gd *clone, have map[string]entry, links map[string]bool, fresh []string) (map[string]bool, *Failure) {
	if len(fresh) == 0 {
		return nil, nil
	}
	rules := map[string]string{}
	for _, p := range fresh {
		for _, d := range append([]string{""}, parents(p)...) {
			if links[d] {
				break
			}
			name := path.Join(d, ".gitignore")
			if e, ok := have[name]; ok && (e.mode == modeFile || e.mode == modeExec) {
				rules[name] = e.sha
			}
		}
	}
	if len(rules) == 0 {
		return nil, nil
	}
	work, err := os.MkdirTemp("", "tm-git-ignore-")
	if err != nil {
		return nil, &Failure{Step: StepCommit, Detail: err.Error()}
	}
	defer os.RemoveAll(work)
	for name, sha := range rules {
		res := r.git(ctx, call{repo: gd, args: []string{"cat-file", "blob", sha}, max: maxErrors})
		if res.code != 0 || res.cut {
			return nil, &Failure{Step: StepCommit, Detail: name + " in the backup repository cannot be read"}
		}
		dest := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return nil, &Failure{Step: StepCommit, Detail: err.Error()}
		}
		if err := os.WriteFile(dest, res.out, 0o600); err != nil {
			return nil, &Failure{Step: StepCommit, Detail: err.Error()}
		}
	}
	res := r.git(ctx, call{repo: gd, cwd: work, env: []string{"GIT_WORK_TREE=" + work}, stdin: []byte(strings.Join(fresh, "\x00") + "\x00"),
		args: []string{"check-ignore", "--no-index", "-z", "--stdin"}})
	if res.code != 0 && res.code != 1 {
		return nil, failed(StepCommit, res)
	}
	out := map[string]bool{}
	for _, p := range strings.Split(string(res.out), "\x00") {
		if p != "" {
			out[p] = true
			r.warnf("Not pushing %s: the .gitignore of the backup repository excludes it", strconv.Quote(p))
		}
	}
	return out, nil
}
