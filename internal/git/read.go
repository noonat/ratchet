package git

import (
	"context"
	"encoding/hex"
	"path"
	"slices"
	"strings"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

// CheckTree refuses what is not an object's id, which git could read as an
// option or as another way to name a tree. CLI and its fake call it.
func CheckTree(tree string) error {
	if _, err := hex.DecodeString(tree); err != nil || (len(tree) != 40 && len(tree) != 64) {
		return errors.New("not the id of a tree: \"" + tree + "\"")
	}
	return nil
}

// CheckPath refuses a path that is not relative to the work tree's root, or that
// leaves it. A folder's path can end in a slash.
func CheckPath(p string) error {
	clean := path.Clean(p)
	if p == "" || strings.ContainsRune(p, 0) || path.IsAbs(p) || clean != strings.TrimSuffix(p, "/") ||
		clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return errors.New("not a path in a work tree: \"" + p + "\"")
	}
	return nil
}

// Root returns the root of the work tree that holds the folder dir.
func (g *CLI) Root(ctx context.Context, dir string) (string, error) {
	out, err := g.run(ctx, command{dir: dir, args: []string{"rev-parse", "--show-toplevel"}})
	if err != nil {
		// Any other failure, such as a repository that another user owns, is an
		// error: the folder is in git.
		if out.result.End == proc.EndExited && strings.Contains(string(out.stderr), "not a git repository (or ") {
			return "", errors.Wrap(ErrNotRepository, dir)
		}
		return "", err
	}
	return strings.TrimSuffix(string(out.stdout), "\n"), nil
}

// Head returns the commit that HEAD names, and its tree.
func (g *CLI) Head(ctx context.Context, root string) (Head, error) {
	out, err := g.run(ctx, command{dir: root, args: []string{"rev-parse", "HEAD^{commit}", "HEAD^{tree}"}})
	if err == nil {
		commit, tree, _ := strings.Cut(strings.TrimSuffix(string(out.stdout), "\n"), "\n")
		return Head{Commit: commit, Tree: tree}, nil
	}
	if g.unborn(ctx, root) {
		return Head{}, errors.Wrap(ErrNoCommit, root)
	}
	return Head{}, err
}

// unborn reports whether HEAD names a branch that has no commit yet. For a
// broken branch git answers the same, but warns where the refs are listed.
func (g *CLI) unborn(ctx context.Context, root string) bool {
	branch, err := g.line(ctx, root, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return false
	}
	out, err := g.run(ctx, command{dir: root, args: []string{"for-each-ref", "--format=%(refname)", branch}})
	// A pattern also matches the branches under it, whose names are longer.
	return err == nil && len(out.stderr) == 0 &&
		!slices.Contains(strings.Split(string(out.stdout), "\n"), branch)
}

// ChangedPaths returns the paths that differ between two trees.
func (g *CLI) ChangedPaths(ctx context.Context, root, from, to string) ([]Change, error) {
	for _, tree := range []string{from, to} {
		if err := CheckTree(tree); err != nil {
			return nil, err
		}
	}
	out, err := g.run(ctx, command{dir: root, args: []string{
		"diff-tree", "-r", "-z", "--ignore-submodules=none", "--name-status", from, to,
	}})
	if err != nil {
		return nil, err
	}
	var changes []Change
	fields := records(out.stdout)
	for i := 0; i+1 < len(fields); i += 2 {
		kind := KindChanged
		switch fields[i] {
		case "A":
			kind = KindAdded
		case "D":
			kind = KindDeleted
		}
		changes = append(changes, Change{Path: fields[i+1], Kind: kind})
	}
	return changes, nil
}

// File returns the content of the file at the path in the tree.
func (g *CLI) File(ctx context.Context, root, tree, p string) ([]byte, error) {
	if err := CheckTree(tree); err != nil {
		return nil, err
	}
	if err := CheckPath(p); err != nil {
		return nil, err
	}
	// The entry is looked up first, so that a missing file is not taken for a
	// failure, and the other way round.
	out, err := g.run(ctx, command{dir: root, literal: true, args: []string{"ls-tree", "-z", "--full-tree", tree, "--", p}})
	if err != nil {
		return nil, err
	}
	for _, entry := range records(out.stdout) {
		// <mode> SP <type> SP <id> TAB <path>
		meta, name, _ := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if name != p || len(fields) != 3 || fields[1] != "blob" {
			continue
		}
		content, err := g.run(ctx, command{dir: root, args: []string{"cat-file", "blob", fields[2]}})
		if err != nil {
			return nil, err
		}
		return content.stdout, nil
	}
	return nil, errors.Wrap(ErrNoFile, p)
}

// Tracked reports whether the index holds the file.
func (g *CLI) Tracked(ctx context.Context, root, p string) (bool, error) {
	if err := CheckPath(p); err != nil {
		return false, err
	}
	out, err := g.run(ctx, command{
		dir: root, literal: true, args: []string{"ls-files", "-z", "--cached", "--full-name", "--", p},
	})
	if err != nil {
		return false, err
	}
	// A folder lists the files under it, and is not one of them.
	return slices.Contains(records(out.stdout), p), nil
}

// Ignored reports whether git ignores the path.
func (g *CLI) Ignored(ctx context.Context, root, p string) (bool, error) {
	if err := CheckPath(p); err != nil {
		return false, err
	}
	// The ./ keeps a name that starts with - or : from being read as an option or
	// as pathspec magic.
	out, err := g.run(ctx, command{dir: root, args: []string{"check-ignore", "-q", "--", "./" + p}})
	switch {
	case err == nil:
		return true, nil
	case out.result.End == proc.EndExited && out.result.Code == 1:
		return false, nil
	}
	return false, err
}

// LinkedWorktree reports whether the work tree is a linked one, and returns the
// git folder of the repository it belongs to.
func (g *CLI) LinkedWorktree(ctx context.Context, root string) (string, bool, error) {
	own, err := g.line(ctx, root, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return "", false, err
	}
	common, err := g.line(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", false, err
	}
	return common, own != common, nil
}
