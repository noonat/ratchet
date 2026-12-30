package gitfake_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
)

// backend is what a case does to a repository beside the operations of git.Git,
// which real git and the fake each do in their own way.
type backend interface {
	init(dir string)
	outside(dir string)
	commitAll(root string)
	stage(root string, paths ...string)
	untrack(root string, paths ...string)
	unmerge(root, path string)
	ignore(root string, patterns ...string)
	refuseCommit(root string)
	warnCommit(root string)
	loseCommit(root string, made bool)
	// uncheckout empties the folder of an inner repository, .git and all.
	uncheckout(root string)
	// restore repairs what made a commit's outcome unreadable.
	restore(root string)
}

// world is what one case runs in: a folder, an implementation of git.Git, and
// the transcript of what it answered.
type world struct {
	t    testing.TB
	ctx  context.Context
	git  git.Git
	repo backend
	// dir holds all that the case makes. Its links are resolved.
	dir    string
	lines  []string
	labels map[string]string
}

func newWorld(t testing.TB) *world {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, ctx: t.Context(), dir: dir, labels: map[string]string{}}
}

func fakeWorld(t testing.TB, reporter gitfake.Reporter) *world {
	t.Helper()
	w := newWorld(t)
	fake := gitfake.New(reporter)
	w.git, w.repo = fake, &faked{fake: fake}
	return w
}

func realWorld(t testing.TB) *world {
	t.Helper()
	w := newWorld(t)
	cli, err := git.New(git.Config{Env: os.Environ(), TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	w.git, w.repo = cli, &installed{t: t}
	return w
}

// path returns the absolute path of a file of the case.
func (w *world) path(name string) string { return filepath.Join(w.dir, name) }

func (w *world) check(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) write(name, content string) {
	w.t.Helper()
	w.check(os.MkdirAll(filepath.Dir(w.path(name)), 0o700))
	w.check(os.WriteFile(w.path(name), []byte(content), 0o600))
}

func (w *world) mkdir(name string) {
	w.t.Helper()
	w.check(os.MkdirAll(w.path(name), 0o700))
}

func (w *world) remove(name string) {
	w.t.Helper()
	w.check(os.RemoveAll(w.path(name)))
}

func (w *world) link(target, name string) {
	w.t.Helper()
	w.check(os.Symlink(target, w.path(name)))
}

// init makes a repository in the folder, holding the files, given as names and
// contents in turn.
func (w *world) init(name string, content ...string) string {
	w.t.Helper()
	w.mkdir(name)
	w.repo.init(w.path(name))
	for i := 0; i < len(content); i += 2 {
		w.write(name+"/"+content[i], content[i+1])
	}
	return w.path(name)
}

// committed is init with a commit of the files.
func (w *world) committed(name string, content ...string) string {
	w.t.Helper()
	root := w.init(name, content...)
	w.repo.commitAll(root)
	return root
}

var ids = regexp.MustCompile(`[0-9a-f]{40}`)

// say adds a line to the transcript. An id is replaced by a label in the order
// of first appearance, so that two transcripts agree on which ids are equal, and
// the case's folder by "$".
func (w *world) say(what string, values ...any) {
	parts := []string{what + ":"}
	for _, v := range values {
		switch v := v.(type) {
		case nil:
			parts = append(parts, "ok")
		case error:
			parts = append(parts, describe(v))
		case []byte:
			parts = append(parts, fmt.Sprintf("%q", v))
		default:
			parts = append(parts, fmt.Sprintf("%v", v))
		}
	}
	line := strings.ReplaceAll(strings.Join(parts, " "), w.dir, "$")
	w.lines = append(w.lines, ids.ReplaceAllStringFunc(line, func(id string) string {
		if w.labels[id] == "" {
			w.labels[id] = "@" + fmt.Sprint(len(w.labels)+1)
		}
		return w.labels[id]
	}))
}

// describe reduces an error to what a caller can tell it by.
func describe(err error) string {
	for _, typed := range []struct {
		is   error
		name string
	}{
		{
			is:   context.Canceled,
			name: "canceled",
		},
		{
			is:   git.ErrNotRepository,
			name: "ErrNotRepository",
		},
		{
			is:   git.ErrNoCommit,
			name: "ErrNoCommit",
		},
		{
			is:   git.ErrNoFile,
			name: "ErrNoFile",
		},
		{
			is:   git.ErrOutcomeUnknown,
			name: "ErrOutcomeUnknown",
		},
		{
			is:   gitfake.ErrNotModeled,
			name: "NOT MODELED",
		},
	} {
		if errors.Is(err, typed.is) {
			return typed.name
		}
	}
	var unmerged *git.UnmergedError
	var submodule *git.SubmoduleError
	var command *git.CommandError
	switch {
	case errors.As(err, &unmerged):
		return fmt.Sprintf("unmerged %q", unmerged.Paths)
	case errors.As(err, &submodule):
		return fmt.Sprintf("submodule %q", submodule.Paths)
	case errors.As(err, &command):
		return "git-failed"
	}
	for _, refusal := range []string{
		"not the id of a tree",
		"not a path in a work tree",
		"a commit needs paths and a message",
		"is a folder",
		"needs an absolute path",
	} {
		if strings.Contains(err.Error(), refusal) {
			return "refused(" + refusal + ")"
		}
	}
	return "error"
}

// The operations, each recorded. Those a case uses further return their answer.

func (w *world) root(name string) {
	root, err := w.git.Root(w.ctx, w.path(name))
	w.say("root "+name, root, err)
}

func (w *world) head(name string) git.Head {
	head, err := w.git.Head(w.ctx, w.path(name))
	w.say("head "+name, head.Commit, head.Tree, err)
	return head
}

func (w *world) fingerprint(name string, o git.FingerprintOptions) string {
	tree, err := w.git.Fingerprint(w.ctx, w.path(name), o)
	w.say("fingerprint "+name, tree, err)
	return tree
}

func (w *world) changes(name, from, to string) {
	changes, err := w.git.ChangedPaths(w.ctx, w.path(name), from, to)
	var parts []string
	for _, c := range changes {
		parts = append(parts, fmt.Sprintf("%s %q", [...]string{"?", "A", "M", "D"}[c.Kind], c.Path))
	}
	w.say("changes "+name, strings.Join(parts, ", "), err)
}

func (w *world) file(name, tree, path string) {
	content, err := w.git.File(w.ctx, w.path(name), tree, path)
	w.say("file "+strconv.Quote(path), content, err)
}

func (w *world) tracked(name string, paths ...string) {
	for _, p := range paths {
		tracked, err := w.git.Tracked(w.ctx, w.path(name), p)
		w.say("tracked "+p, tracked, err)
	}
}

func (w *world) ignored(name string, paths ...string) {
	for _, p := range paths {
		ignored, err := w.git.Ignored(w.ctx, w.path(name), p)
		w.say("ignored "+p, ignored, err)
	}
}

func (w *world) commit(name, message string, paths ...string) string {
	result, err := w.git.Commit(w.ctx, w.path(name), git.CommitOptions{Paths: paths, Message: message})
	w.say("commit "+strings.Join(paths, " "), result.Commit, len(result.Warnings) > 0, err)
	return result.Commit
}

func (w *world) linked(name string) {
	common, linked, err := w.git.LinkedWorktree(w.ctx, w.path(name))
	w.say("linked "+name, common, linked, err)
}

func (w *world) add(name, path, tree string) {
	w.say("add "+path, w.git.AddWorktree(w.ctx, w.path(name), w.absolute(path), tree, 0))
}

func (w *world) drop(name, path string) {
	w.say("remove "+path, w.git.RemoveWorktree(w.ctx, w.path(name), w.absolute(path)))
}

// absolute returns the case's path of a name, or the name itself when it starts
// with "./", to ask with a relative path.
func (w *world) absolute(name string) string {
	if strings.HasPrefix(name, "./") {
		return name
	}
	return w.path(name)
}

// listing records the files under the folder.
func (w *world) listing(name string) {
	var found []string
	err := filepath.WalkDir(w.path(name), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.Name() == ".git" {
			if err == nil && d.IsDir() {
				return filepath.SkipDir
			}
			return err
		}
		relative, err := filepath.Rel(w.path(name), path)
		switch {
		case err != nil:
			return err
		case d.IsDir():
			relative += "/"
		}
		found = append(found, relative)
		return nil
	})
	slices.Sort(found)
	if errors.Is(err, os.ErrNotExist) {
		w.say("listing "+name, "absent")
		return
	}
	w.check(err)
	w.say("listing "+name, strings.Join(found, " "))
}

// faked sets up a repository of the fake.
type faked struct {
	fake *gitfake.Fake
}

func (f *faked) init(dir string)                      { f.fake.Init(dir) }
func (f *faked) outside(dir string)                   { f.fake.Outside(dir) }
func (f *faked) commitAll(root string)                { f.fake.CommitAll(root) }
func (f *faked) stage(root string, paths ...string)   { f.fake.Stage(root, paths...) }
func (f *faked) untrack(root string, paths ...string) { f.fake.Untrack(root, paths...) }
func (f *faked) unmerge(root, path string)            { f.fake.Unmerge(root, path) }
func (f *faked) ignore(root string, p ...string)      { f.fake.Ignore(root, p...) }
func (f *faked) refuseCommit(root string)             { f.fake.RefuseCommit(root, "refused by the hook") }
func (f *faked) warnCommit(root string)               { f.fake.WarnCommit(root, "stopped") }
func (f *faked) loseCommit(root string, made bool)    { f.fake.LoseCommit(root, made) }
func (f *faked) restore(string)                       {}
func (f *faked) uncheckout(root string)               { f.fake.Uncheckout(root) }

// installed sets up a repository with the installed git.
type installed struct {
	t testing.TB
	// setups numbers the commits of the setup, so that two of one second with
	// the same files and parent are still two, as the fake's are.
	setups int
}

func (r *installed) run(dir, stdin string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v in %s: %v: %s", args, dir, err, out)
	}
	return strings.TrimSuffix(string(out), "\n")
}

func (r *installed) init(dir string)  { r.run(dir, "", "init", "-q") }
func (r *installed) outside(_ string) {}

func (r *installed) commitAll(root string) {
	r.setups++
	r.run(root, "", "add", "-A")
	r.run(root, "", "commit", "-q", "--allow-empty", "-m", "setup "+strconv.Itoa(r.setups))
}

func (r *installed) stage(root string, paths ...string) {
	r.run(root, "", append([]string{"add", "-A", "--"}, paths...)...)
}

func (r *installed) untrack(root string, paths ...string) {
	r.run(root, "", append([]string{"rm", "-r", "-f", "--cached", "-q", "--"}, paths...)...)
}

func (r *installed) unmerge(root, path string) {
	blob := r.run(root, "unmerged", "hash-object", "-w", "--stdin")
	info := "0 " + strings.Repeat("0", 40) + "\t" + path + "\n"
	for _, stage := range []string{"1", "2", "3"} {
		info += "100644 " + blob + " " + stage + "\t" + path + "\n"
	}
	r.run(root, info, "update-index", "--index-info")
}

func (r *installed) ignore(root string, patterns ...string) {
	r.t.Helper()
	exclude := filepath.Join(root, ".git", "info", "exclude")
	content, err := os.ReadFile(exclude)
	if err != nil {
		r.t.Fatal(err)
	}
	for _, p := range patterns {
		content = append(content, "\n/"+p+"\n"...)
	}
	if err := os.WriteFile(exclude, content, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *installed) uncheckout(root string) {
	r.t.Helper()
	entries, err := os.ReadDir(root)
	for _, e := range entries {
		if err == nil {
			err = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

// hook installs a hook that acts once, on a commit that Ratchet makes.
func (r *installed) hook(root, name, script string) {
	r.t.Helper()
	// The work trees of a repository share the hooks.
	dir := filepath.Join(r.run(root, "", "rev-parse", "--path-format=absolute", "--git-common-dir"), "hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	// One hook at a time is armed, as the fake holds one outcome.
	for _, armed := range []string{"pre-commit", "post-commit"} {
		if err := os.Remove(filepath.Join(dir, armed)); err != nil && !os.IsNotExist(err) {
			r.t.Fatal(err)
		}
	}
	testutil.WriteScript(
		r.t,
		filepath.Join(dir, name),
		"#!/bin/sh\ncase \"$GIT_REFLOG_ACTION\" in *ratchet*) ;; *) exit 0 ;; esac\nrm -- \"$0\"\n"+script+"\n",
	)
	// The test's global configuration turns hooks off.
	r.run(root, "", "config", "core.hooksPath", dir)
}

func (r *installed) refuseCommit(root string) {
	r.hook(root, "pre-commit", "echo refused by the hook >&2\nexit 1")
}

// The hook's parent is the git that is committing, which the test started.
func (r *installed) warnCommit(root string) { r.hook(root, "post-commit", "kill -KILL $PPID") }

// Without HEAD, git reads nothing of the repository.
func (r *installed) loseCommit(root string, made bool) {
	hide := "head=$(git rev-parse --git-path HEAD) && mv \"$head\" \"$head.hidden\""
	if made {
		r.hook(root, "post-commit", hide)
		return
	}
	r.hook(root, "pre-commit", hide+"\nexit 1")
}

func (r *installed) restore(root string) {
	r.t.Helper()
	// Git cannot be asked, since HEAD is what is missing. A linked work tree's
	// .git is a file that names its git folder.
	dir := filepath.Join(root, ".git")
	if content, err := os.ReadFile(dir); err == nil {
		dir = strings.TrimSpace(strings.TrimPrefix(string(content), "gitdir: "))
	}
	head := filepath.Join(dir, "HEAD")
	// The hook has not run when the commit failed before it.
	if err := os.Rename(head+".hidden", head); err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
}
