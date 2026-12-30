// Package gitfake is a git.Git that keeps trees, refs, HEAD and the index in
// memory, for the tests of the packages above internal/git (ENG-13). Only test
// files import it, and its contract tests run each case on it and on real git.
//
// A work tree is a real folder that Init declared. Its files are read from disk,
// so a test writes them as it would in a repository, and no .git folder is made.
//
// The fake fails the test, and returns an error, for these:
//   - a folder that is neither in a declared work tree nor declared outside git
//   - a root that is not the root of a work tree, except in Fingerprint and Root
//   - a .git that Init did not declare, or a .gitignore or .gitattributes file,
//     in a work tree
//   - a repository inside another that has no commit, or whose folder was
//     emptied without Uncheckout
//   - a file that is not regular, a folder or a symbolic link
//   - an ignore pattern with a wildcard or a "!"
//   - a path to commit or to check that is inside an inner repository or past a
//     symbolic link
//   - a work tree added inside another
//   - a commit that puts a folder where an unmerged file is, or a file where a
//     folder holds an unmerged one
//   - a Stage or an Untrack of a path where there is nothing for it to do
//
// It does not model these, and cannot tell that a test depends on them: hooks,
// signing, filters and line ending conversion, the configuration of git, ignore
// files outside the work tree, sparse checkouts, assume-unchanged entries,
// branches, merges beyond unmerged paths, index.lock, timeouts, the folder for
// temporary files, SHA-256 repositories, and another process that changes the
// repository. A commit's message is checked and not kept. A test that needs one
// of them uses real git.
package gitfake

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/noonat/ratchet/internal/errors"
)

// Reporter is what the fake needs of a test. A *testing.T is one.
type Reporter interface {
	// Helper marks a frame to omit from test failure locations.
	Helper()
	// Errorf records a test failure and allows execution to continue.
	Errorf(format string, args ...any)
}

// Fake holds the repositories of one test. It is safe for concurrent use.
type Fake struct {
	t  Reporter
	mu sync.Mutex
	// trees maps each work tree's root to it.
	trees map[string]*worktree
	// outside are the folders declared to be in no repository.
	outside []string
}

// repository is what the work trees of one repository share.
type repository struct {
	// main is the root of the work tree that is not a linked one.
	main string
	// objects maps the id of a tree to its files, and commits the id of a commit
	// to the id of its tree.
	objects map[string]snapshot
	commits map[string]string
	// made counts the commits, so that two with one tree have two ids.
	made    int
	ignored []string
	// next is what the next commit does in place of succeeding.
	next outcome
}

type worktree struct {
	repo   *repository
	linked bool
	// head is the commit HEAD names, empty before the first.
	head string
	// index maps each path the index holds to the commit of an inner repository,
	// or to "" for a file, whose content is read from disk.
	index    map[string]string
	unmerged map[string]struct{}
	// intents are the paths of the index whose entry only has the intent to add,
	// which a commit that could not be read leaves.
	intents map[string]struct{}
}

// outcome says how a commit ends.
type outcome struct {
	refused string
	warning string
	unknown bool
	made    bool
}

// ErrNotModeled is returned for what the fake does not model.
var ErrNotModeled = errors.New("gitfake does not model this")

// New returns a fake with no repositories.
func New(t Reporter) *Fake {
	return &Fake{t: t, trees: map[string]*worktree{}}
}

// refuse fails the test. It does not stop it, because the caller can be on
// another goroutine than the test's.
func (f *Fake) refuse(what string) error {
	f.t.Helper()
	err := errors.Wrap(ErrNotModeled, what)
	f.t.Errorf("%v", err)
	return err
}

// resolve returns the folder or file with the links in it resolved, as far as it
// exists.
func resolve(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolve(parent), filepath.Base(p))
}

// contains reports whether dir is the folder or inside it. Both are resolved.
func contains(folder, dir string) bool {
	rel, err := filepath.Rel(folder, dir)
	return err == nil && filepath.IsLocal(rel)
}

// holding returns the root of the innermost work tree that holds the folder,
// which is resolved, or "".
func (f *Fake) holding(dir string) string {
	found := ""
	for root := range f.trees {
		if contains(root, dir) && len(root) > len(found) {
			found = root
		}
	}
	return found
}

// Init declares an empty repository with its work tree at the folder, which
// exists. A folder inside another work tree becomes an inner repository.
func (f *Fake) Init(dir string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	root := resolve(dir)
	if info, err := os.Stat(root); err != nil || !info.IsDir() || f.trees[root] != nil {
		f.t.Errorf("gitfake: Init needs a folder that is not yet a work tree: %s", dir)
		return
	}
	repo := &repository{main: root, objects: map[string]snapshot{}, commits: map[string]string{}}
	f.trees[root] = &worktree{
		repo: repo, index: map[string]string{},
		unmerged: map[string]struct{}{}, intents: map[string]struct{}{},
	}
}

// Outside declares that the folder, and all under it that Init did not declare,
// is in no repository.
func (f *Fake) Outside(dir string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outside = append(f.outside, resolve(dir))
}

// setup returns the work tree at the root for a method that sets up a test, or
// nil after failing the test.
func (f *Fake) setup(root string) *worktree {
	f.t.Helper()
	w := f.trees[resolve(root)]
	if w == nil {
		f.t.Errorf("gitfake: no work tree at %s", root)
	}
	return w
}

// Stage records in the index what is on disk at each path, a file or a folder,
// and takes out of it what is gone, as git add -A does. A path where there is
// nothing to do either with fails the test.
func (f *Fake) Stage(root string, paths ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.setup(root)
	if w == nil {
		return
	}
	dir := resolve(root)
	held, _, err := f.snapshot(dir, w, false)
	if err != nil {
		f.t.Errorf("gitfake: staging in %s: %v", root, err)
		return
	}
	for _, p := range paths {
		name := strings.TrimSuffix(p, "/")
		found, listed := under(held.paths(), name), w.listed(name)
		if len(found) == 0 && len(listed) == 0 {
			f.t.Errorf("gitfake: git add finds nothing at %s", p)
			continue
		}
		for _, q := range listed {
			// An inner repository that is not checked out stays as it is.
			info, err := os.Lstat(filepath.Join(dir, q))
			if w.index[q] == "" || err != nil || !info.IsDir() {
				w.remove(q)
			}
		}
		for _, q := range found {
			recorded := ""
			if held[q].mode == fileModeGitlink {
				recorded = held[q].data
			}
			w.add(q, recorded)
		}
	}
}

// Untrack removes each path, a file or the files under a folder, from the index
// and leaves them on disk, as git rm -r --cached does. A path that the index
// does not hold fails the test.
func (f *Fake) Untrack(root string, paths ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.setup(root)
	if w == nil {
		return
	}
	for _, p := range paths {
		listed := w.listed(strings.TrimSuffix(p, "/"))
		if len(listed) == 0 {
			f.t.Errorf("gitfake: the index holds nothing at %s", p)
		}
		for _, q := range listed {
			w.remove(q)
		}
	}
}

// under returns those of the paths that are the name or are under it.
func under(paths []string, name string) []string {
	return slices.DeleteFunc(paths, func(p string) bool { return p != name && !strings.HasPrefix(p, name+"/") })
}

// listed returns the paths of the index at or under the name, or under it alone
// when the name ends in a slash.
func (w *worktree) listed(name string) []string {
	paths := slices.Sorted(maps.Keys(w.index))
	if strings.HasSuffix(name, "/") {
		return slices.DeleteFunc(paths, func(p string) bool { return !strings.HasPrefix(p, name) })
	}
	return under(paths, name)
}

// add puts the path in the index, in place of what it cannot hold beside it: a
// file where the path has a folder, and the files under the path. The sides of
// an unmerged path are not what git add replaces, and stay.
func (w *worktree) add(p, recorded string) {
	for q := range w.index {
		if _, unmerged := w.unmerged[q]; !unmerged && (strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/")) {
			w.remove(q)
		}
	}
	delete(w.unmerged, p)
	delete(w.intents, p)
	w.index[p] = recorded
}

func (w *worktree) remove(p string) {
	delete(w.index, p)
	delete(w.unmerged, p)
	delete(w.intents, p)
}

// Unmerge marks the path as left unmerged by a merge.
func (f *Fake) Unmerge(root, p string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if w := f.setup(root); w != nil {
		w.index[p] = ""
		w.unmerged[p] = struct{}{}
		delete(w.intents, p)
	}
}

// Uncheckout empties the folder of an inner repository and forgets it, as
// a submodule that is not checked out: the repository around it keeps its entry.
func (f *Fake) Uncheckout(root string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setup(root) == nil {
		return
	}
	dir := resolve(root)
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		if err == nil {
			err = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	if err != nil {
		f.t.Errorf("gitfake: emptying %s: %v", root, err)
	}
	delete(f.trees, dir)
}

// Ignore adds ignore rules, each the path of a file or folder from the root. One
// that ends in a slash matches only a folder.
func (f *Fake) Ignore(root string, patterns ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.setup(root)
	if w == nil {
		return
	}
	for _, p := range patterns {
		if strings.ContainsAny(p, "*?[\\!") || strings.HasPrefix(p, "/") {
			_ = f.refuse("the ignore pattern " + p)
			continue
		}
		w.repo.ignored = append(w.repo.ignored, p)
	}
}

// CommitAll commits every file of the work tree that is tracked or not ignored,
// and returns the commit's id.
func (f *Fake) CommitAll(root string) string {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.setup(root)
	if w == nil {
		return ""
	}
	files, _, err := f.snapshot(resolve(root), w, false)
	if err != nil {
		f.t.Errorf("gitfake: committing %s: %v", root, err)
		return ""
	}
	// git add leaves the entry of an inner repository that is not checked out.
	for p, recorded := range w.index {
		if _, ok := files[p]; ok || recorded == "" {
			continue
		}
		if info, err := os.Lstat(filepath.Join(resolve(root), p)); err == nil && info.IsDir() {
			files[p] = entry{mode: fileModeGitlink, data: recorded}
		}
	}
	w.index, w.unmerged, w.intents = indexOf(files), map[string]struct{}{}, map[string]struct{}{}
	return w.commit(files)
}

// RefuseCommit makes the next commit fail as a hook would, with the output.
func (f *Fake) RefuseCommit(root, output string) { f.arm(root, outcome{refused: output}) }

// WarnCommit makes the next commit succeed with a warning that holds the text.
func (f *Fake) WarnCommit(root, warning string) { f.arm(root, outcome{warning: warning}) }

// LoseCommit makes the next commit return git.ErrOutcomeUnknown, after making
// the commit or without making it.
func (f *Fake) LoseCommit(root string, made bool) { f.arm(root, outcome{unknown: true, made: made}) }

func (f *Fake) arm(root string, o outcome) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if w := f.setup(root); w != nil {
		w.repo.next = o
	}
}

// commit records the files as a commit on HEAD and returns its id.
func (w *worktree) commit(files snapshot) string {
	w.repo.made++
	tree := w.repo.store(files)
	commit := hashed("commit", tree, w.head, w.repo.main, itoa(w.repo.made))
	w.repo.commits[commit] = tree
	w.head = commit
	return commit
}

func (r *repository) store(files snapshot) string {
	id := files.id()
	r.objects[id] = maps.Clone(files)
	return id
}

// lookup returns the files of a tree, or of the tree of a commit.
func (r *repository) lookup(id string) (snapshot, error) {
	if tree, ok := r.commits[id]; ok {
		id = tree
	}
	files, ok := r.objects[id]
	if !ok {
		return nil, errors.New("the repository has no tree " + id)
	}
	return files, nil
}

// isIgnored reports whether a rule matches the path or a folder above it. A
// folder says that the path itself is one.
func (r *repository) isIgnored(p string, folder bool) bool {
	parts := strings.Split(p, "/")
	for i := range parts {
		prefix := strings.Join(parts[:i+1], "/")
		isFolder := folder || i < len(parts)-1
		if slices.Contains(r.ignored, prefix) || (isFolder && slices.Contains(r.ignored, prefix+"/")) {
			return true
		}
	}
	return false
}
