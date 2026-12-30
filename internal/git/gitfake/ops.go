package gitfake

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/proc"
)

var _ git.Git = (*Fake)(nil)

// ended returns the error of a context that is over.
func ended(ctx context.Context) error {
	return errors.Wrap(ctx.Err(), "gitfake")
}

// failed is the error of a git command that exits with a failure.
func failed(command, output string) error {
	return errors.Wrap(&git.CommandError{
		Args:   []string{command},
		Result: proc.Result{End: proc.EndExited, Code: 1},
		Stderr: output,
	}, "gitfake")
}

// open returns the work tree at root and its resolved path, for an operation.
// The caller holds the lock.
func (f *Fake) open(ctx context.Context, operation, root string) (*worktree, string, error) {
	f.t.Helper()
	if err := ended(ctx); err != nil {
		return nil, "", err
	}
	dir := resolve(root)
	if w := f.trees[dir]; w != nil {
		return w, dir, nil
	}
	if f.holding(dir) != "" {
		return nil, "", f.refuse(operation + " below the root of a work tree, at " + root)
	}
	if f.isOutside(dir) {
		return nil, "", failed(operation, "not a git repository")
	}
	return nil, "", f.refuse(operation + " in a folder that was not declared: " + root)
}

func (f *Fake) isOutside(dir string) bool {
	return slices.ContainsFunc(f.outside, func(o string) bool { return contains(o, dir) })
}

// Root returns the root of the work tree that holds the folder dir.
func (f *Fake) Root(ctx context.Context, dir string) (string, error) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.root(ctx, dir)
}

func (f *Fake) root(ctx context.Context, dir string) (string, error) {
	f.t.Helper()
	if err := ended(ctx); err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", errors.Wrap(err, "running git in "+dir)
	}
	if !info.IsDir() {
		return "", errors.New("running git in " + dir + ": not a folder")
	}
	resolved := resolve(dir)
	root := f.holding(resolved)
	if root == "" {
		if f.isOutside(resolved) {
			return "", errors.Wrap(git.ErrNotRepository, dir)
		}
		return "", f.refuse("a folder that was not declared: " + dir)
	}
	// A .git on the way up is a repository that the fake does not know.
	for d := resolved; d != root; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); !errors.Is(err, fs.ErrNotExist) {
			return "", f.refuse("a .git in " + d)
		}
	}
	return root, nil
}

// Head returns the commit that HEAD names, and its tree.
func (f *Fake) Head(ctx context.Context, root string) (git.Head, error) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "rev-parse", root)
	if err != nil {
		return git.Head{}, err
	}
	return w.headOf(root)
}

func (w *worktree) headOf(root string) (git.Head, error) {
	if w.head == "" {
		return git.Head{}, errors.Wrap(git.ErrNoCommit, root)
	}
	return git.Head{Commit: w.head, Tree: w.repo.commits[w.head]}, nil
}

// Fingerprint returns the tree of the files of the work tree as they are on
// disk.
func (f *Fake) Fingerprint(ctx context.Context, dir string, o git.FingerprintOptions) (string, error) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	root, err := f.root(ctx, dir)
	if err != nil {
		return "", err
	}
	w := f.trees[root]
	if _, err := w.headOf(root); err != nil {
		return "", err
	}
	if len(w.unmerged) > 0 {
		var paths []string
		for p := range w.unmerged {
			paths = append(paths, p)
		}
		slices.Sort(paths)
		return "", errors.Wrap(&git.UnmergedError{Paths: paths}, root)
	}
	held, changed, err := f.snapshot(root, w, true)
	if err != nil {
		return "", err
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		return "", errors.Wrap(&git.SubmoduleError{Paths: changed}, root)
	}
	delete(held, git.Relative(root, o.Plan))
	return w.repo.store(held), nil
}

// ChangedPaths returns the paths that differ between two trees.
func (f *Fake) ChangedPaths(ctx context.Context, root, from, to string) ([]git.Change, error) {
	f.t.Helper()
	for _, tree := range []string{from, to} {
		if err := git.CheckTree(tree); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "diff-tree", root)
	if err != nil {
		return nil, err
	}
	before, err := w.repo.lookup(from)
	if err != nil {
		return nil, failed("diff-tree", err.Error())
	}
	after, err := w.repo.lookup(to)
	if err != nil {
		return nil, failed("diff-tree", err.Error())
	}
	var changes []git.Change
	for p, e := range after {
		old, ok := before[p]
		switch {
		case !ok:
			changes = append(changes, git.Change{Path: p, Kind: git.KindAdded})
		case old != e:
			changes = append(changes, git.Change{Path: p, Kind: git.KindChanged})
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			changes = append(changes, git.Change{Path: p, Kind: git.KindDeleted})
		}
	}
	slices.SortFunc(changes, func(a, b git.Change) int { return strings.Compare(a.Path, b.Path) })
	return changes, nil
}

// File returns the content of the file at the path in the tree.
func (f *Fake) File(ctx context.Context, root, tree, p string) ([]byte, error) {
	f.t.Helper()
	if err := git.CheckTree(tree); err != nil {
		return nil, err
	}
	if err := git.CheckPath(p); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "ls-tree", root)
	if err != nil {
		return nil, err
	}
	held, err := w.repo.lookup(tree)
	if err != nil {
		return nil, failed("ls-tree", err.Error())
	}
	e, ok := held[p]
	if !ok || e.mode == fileModeGitlink {
		return nil, errors.Wrap(git.ErrNoFile, p)
	}
	return []byte(e.data), nil
}

// inside refuses a path that is in an inner repository or past a link.
func (f *Fake) inside(root, p string) error {
	f.t.Helper()
	parts := strings.Split(strings.TrimSuffix(p, "/"), "/")
	dir := root
	for _, part := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, part)
		info, err := os.Lstat(dir)
		if err != nil && absent(err) {
			return nil
		}
		if err != nil {
			return errors.Wrap(err, "looking for "+p)
		}
		if info.Mode()&fs.ModeSymlink != 0 || f.trees[dir] != nil {
			return f.refuse("a path past a link or in an inner repository: " + p)
		}
	}
	return nil
}

// Tracked reports whether the index holds the file.
func (f *Fake) Tracked(ctx context.Context, root, p string) (bool, error) {
	f.t.Helper()
	if err := git.CheckPath(p); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "ls-files", root)
	if err != nil {
		return false, err
	}
	_, ok := w.index[p]
	return ok, nil
}

// Ignored reports whether git ignores the path.
func (f *Fake) Ignored(ctx context.Context, root, p string) (bool, error) {
	f.t.Helper()
	if err := git.CheckPath(p); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, dir, err := f.open(ctx, "check-ignore", root)
	if err != nil {
		return false, err
	}
	if err := f.inside(dir, p); err != nil {
		return false, err
	}
	clean := strings.TrimSuffix(p, "/")
	// Git does not ignore a tracked file, or a folder that holds one.
	for entry := range w.index {
		if entry == p || strings.HasPrefix(entry, clean+"/") {
			return false, nil
		}
	}
	info, err := os.Lstat(filepath.Join(dir, clean))
	folder := clean != p || (err == nil && info.IsDir())
	return w.repo.isIgnored(clean, folder), nil
}

// Commit commits the named paths, and nothing else, as they are on disk.
func (f *Fake) Commit(ctx context.Context, root string, o git.CommitOptions) (git.CommitResult, error) {
	f.t.Helper()
	var none git.CommitResult
	if len(o.Paths) == 0 || o.Message == "" {
		return none, errors.New("a commit needs paths and a message")
	}
	for _, p := range o.Paths {
		if err := git.CheckPath(p); err != nil {
			return none, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, dir, err := f.open(ctx, "commit", root)
	if err != nil {
		return none, err
	}
	if _, err := w.headOf(root); err != nil {
		return none, err
	}
	before := w.repo.objects[w.repo.commits[w.head]]
	after, index, err := f.staged(dir, w, before, o.Paths)
	if err != nil {
		return none, err
	}
	// Git takes no commit for a message of white space, or without a change.
	if strings.ContainsRune(o.Message, 0) {
		return none, errors.New("running git in " + root + ": an argument holds a zero byte")
	}
	if !hasSubject(o.Message) {
		return none, failed("commit", "the commit message is empty")
	}
	// What stands for a hook before the commit acts though there is nothing to
	// commit, and what stands for one after it waits for a commit.
	next := w.repo.next
	early := next.refused != "" || (next.unknown && !next.made)
	if early {
		w.repo.next = outcome{}
	}
	if next.refused != "" {
		return none, failed("commit", next.refused)
	}
	unknown := errors.WithMessage(errors.Wrap(git.ErrOutcomeUnknown, "gitfake"), "committing in "+root)
	if next.unknown && !next.made {
		// Nothing shows whether the commit was made, so the entries that were
		// added for new files stay.
		for _, p := range slices.Sorted(maps.Keys(index)) {
			if _, ok := w.index[p]; !ok && index[p] != nil {
				w.add(p, *index[p])
				w.intents[p] = struct{}{}
			}
		}
		return none, unknown
	}
	if after.id() == before.id() {
		return none, failed("commit", "nothing to commit")
	}
	w.repo.next = outcome{}
	// The index entry of a named path is replaced, which resolves it. Another
	// unmerged path stays as it is.
	for p, recorded := range index {
		if recorded == nil {
			w.remove(p)
		} else {
			w.add(p, *recorded)
		}
	}
	result := git.CommitResult{Commit: w.commit(after)}
	if next.unknown {
		return none, unknown
	}
	if next.warning != "" {
		result.Warnings = []string{"the commit " + result.Commit + " was made, and then: " + next.warning}
	}
	return result, nil
}

// staged returns the tree of before with the named paths as they are on disk,
// and what that makes of their index entries, nil for one that goes.
func (f *Fake) staged(
	root string, w *worktree, before snapshot, paths []string,
) (snapshot, map[string]*string, error) {
	f.t.Helper()
	held, _, err := f.snapshot(root, w, false)
	if err != nil {
		return nil, nil, err
	}
	if err := w.keepsIntents(root, held, paths); err != nil {
		return nil, nil, err
	}
	if err := f.replacesUnmerged(root, w, held, paths); err != nil {
		return nil, nil, err
	}
	after, index := maps.Clone(before), map[string]*string{}
	for _, p := range paths {
		if err := f.inside(root, p); err != nil {
			return nil, nil, err
		}
		name := strings.TrimSuffix(p, "/")
		info, err := os.Lstat(filepath.Join(root, name))
		exists := err == nil
		if err != nil && !absent(err) {
			return nil, nil, errors.Wrap(err, "looking for a path to commit")
		}
		// The paths at or under the name that are on disk, in the index or in
		// HEAD.
		found := map[string]struct{}{}
		for _, from := range [][]string{held.paths(), before.paths(), slices.Collect(maps.Keys(w.index))} {
			for _, q := range from {
				if q == name || strings.HasPrefix(q, name+"/") {
					found[q] = struct{}{}
				}
			}
		}
		indexed := slices.ContainsFunc(slices.Collect(maps.Keys(w.index)), func(q string) bool {
			return q == name || strings.HasPrefix(q, name+"/")
		})
		// A slash after the name matches only what is under it, though a file is
		// there now.
		if name != p {
			delete(found, name)
		}
		switch {
		case exists && !indexed && w.repo.isIgnored(name, info.IsDir()):
			return nil, nil, failed("add", "the path is ignored: "+p)
		case len(found) == 0:
			return nil, nil, failed("commit", "pathspec '"+p+"' did not match any file")
		}
		for q := range found {
			e, ok := held[q]
			recorded := w.index[q]
			switch {
			case ok:
				displace(after, q)
				after[q] = e
				index[q] = new(string)
				if e.mode == fileModeGitlink {
					*index[q] = e.data
				}
			// An inner repository that is not checked out stays as it is.
			case recorded != "" && exists && info.IsDir():
			default:
				delete(after, q)
				index[q] = nil
			}
		}
	}
	return after, index, nil
}

// replacesUnmerged fails the test for a commit that puts a folder where an
// unmerged file is, or a file where a folder holds one. git add leaves the sides
// of the file in the index in the first, and takes them out in the second.
func (f *Fake) replacesUnmerged(root string, w *worktree, held snapshot, paths []string) error {
	f.t.Helper()
	for _, p := range paths {
		name := strings.TrimSuffix(p, "/")
		for _, q := range under(held.paths(), name) {
			for unmerged := range w.unmerged {
				switch {
				case strings.HasPrefix(q, unmerged+"/"):
					return f.refuse("a commit that puts a folder where an unmerged file is, at " + root + "/" + unmerged)
				// A slash after a file names no file.
				case strings.HasPrefix(unmerged, q+"/") && (q != name || name == p):
					return f.refuse("a commit that puts a file where a folder holds an unmerged one, at " +
						root + "/" + unmerged)
				}
			}
		}
	}
	return nil
}

// keepsIntents refuses, as the real one does before git runs, a commit whose new
// files would take the place of an entry that only has the intent to add.
func (w *worktree) keepsIntents(root string, held snapshot, paths []string) error {
	for _, p := range paths {
		name := strings.TrimSuffix(p, "/")
		// A path that is not there, as with a slash after a file, adds nothing.
		if _, err := os.Lstat(filepath.Join(root, p)); err != nil {
			continue
		}
		for _, added := range under(held.paths(), name) {
			if _, listed := w.index[added]; listed {
				continue
			}
			for q := range w.intents {
				if strings.HasPrefix(added, q+"/") || strings.HasPrefix(q, added+"/") {
					return errors.New("committing in " + root +
						" would take the place of an entry that only has the intent to add: " + q)
				}
			}
		}
	}
	return nil
}

// displace removes what a tree cannot hold beside the file p: a file where p has
// a folder, and the files of a folder where p is.
func displace(tree snapshot, p string) {
	for q := range tree {
		if strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
			delete(tree, q)
		}
	}
}

// absent reports whether the error says that nothing is at the path, also
// because a folder on the way is a file.
func absent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// hasSubject reports whether git takes the message: it refuses one that holds
// white space and sign-off lines alone.
func hasSubject(message string) bool {
	for line := range strings.Lines(message) {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "Signed-off-by: ") {
			return true
		}
	}
	return false
}

// LinkedWorktree reports whether the work tree is a linked one, and returns the
// git folder of the repository it belongs to.
func (f *Fake) LinkedWorktree(ctx context.Context, root string) (string, bool, error) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "rev-parse", root)
	if err != nil {
		return "", false, err
	}
	return filepath.Join(w.repo.main, ".git"), w.linked, nil
}

// AddWorktree makes a linked work tree at the absolute path, holding the files
// of the tree.
func (f *Fake) AddWorktree(ctx context.Context, root, to, tree string, _ time.Duration) error {
	f.t.Helper()
	if !filepath.IsAbs(to) {
		return errors.New("a work tree needs an absolute path, not \"" + to + "\"")
	}
	if err := git.CheckTree(tree); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "worktree", root)
	if err != nil {
		return err
	}
	target := resolve(to)
	if f.trees[target] != nil {
		return failed("worktree", "a work tree is already registered at "+to)
	}
	if f.holding(target) != "" {
		return f.refuse("a work tree inside another, at " + to)
	}
	held, err := w.repo.lookup(tree)
	if err != nil {
		return failed("read-tree", err.Error())
	}
	if w.head == "" {
		return failed("worktree", "HEAD names no commit")
	}
	inside, err := os.ReadDir(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return failed("worktree", err.Error())
	case len(inside) > 0:
		return failed("worktree", to+" already exists")
	}
	if err := write(target, held); err != nil {
		return err
	}
	f.trees[target] = &worktree{
		repo: w.repo, linked: true, head: w.head, index: indexOf(held), unmerged: map[string]struct{}{},
		intents: map[string]struct{}{},
	}
	return nil
}

// write makes the folder and the files of a tree in it.
func write(dir string, held snapshot) error {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return errors.Wrap(err, "making a work tree")
	}
	for _, p := range held.paths() {
		file, e := filepath.Join(dir, p), held[p]
		folder := filepath.Dir(file)
		if e.mode == fileModeGitlink {
			folder = file
		}
		err := os.MkdirAll(folder, 0o777)
		switch {
		case err != nil || e.mode == fileModeGitlink:
		case e.mode == fileModeSymlink:
			err = os.Symlink(e.data, file)
		case e.mode == fileModeExecutable:
			err = os.WriteFile(file, []byte(e.data), 0o777)
		default:
			err = os.WriteFile(file, []byte(e.data), 0o666)
		}
		if err != nil {
			return errors.Wrap(err, "making a work tree")
		}
	}
	return nil
}

// RemoveWorktree removes a linked work tree and the changes in it.
func (f *Fake) RemoveWorktree(ctx context.Context, root, to string) error {
	f.t.Helper()
	if !filepath.IsAbs(to) {
		return errors.New("a work tree needs an absolute path, not \"" + to + "\"")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w, _, err := f.open(ctx, "worktree", root)
	if err != nil {
		return err
	}
	target := resolve(to)
	removed := f.trees[target]
	if removed == nil || removed.repo != w.repo || !removed.linked {
		return failed("worktree", to+" is not a linked work tree")
	}
	if err := os.RemoveAll(target); err != nil {
		return errors.Wrap(err, "removing a work tree")
	}
	delete(f.trees, target)
	return nil
}
