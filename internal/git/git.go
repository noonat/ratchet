// Package git runs every git command that Ratchet runs (ENG-13).
package git

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
)

// Git names each operation Ratchet uses of git. A root is the root of a work
// tree, as Root returns it, and a path is relative to it, with slashes. A tree
// is the hexadecimal id of a tree or of a commit.
type Git interface {
	// Root returns the root of the work tree that holds the folder dir.
	Root(ctx context.Context, dir string) (string, error)
	// Head returns the commit that HEAD names, and its tree.
	Head(ctx context.Context, root string) (Head, error)
	// Fingerprint returns the tree of the files of the work tree as they are on
	// disk (GATE-8).
	Fingerprint(ctx context.Context, root string, o FingerprintOptions) (string, error)
	// ChangedPaths returns the paths that differ between two trees.
	ChangedPaths(ctx context.Context, root, from, to string) ([]Change, error)
	// File returns the content of the file at the path in the tree, as git
	// stores it.
	File(ctx context.Context, root, tree, path string) ([]byte, error)
	// Commit commits the named paths, and nothing else, as they are on disk.
	Commit(ctx context.Context, root string, o CommitOptions) (CommitResult, error)
	// Tracked reports whether the index holds the file.
	Tracked(ctx context.Context, root, path string) (bool, error)
	// Ignored reports whether git ignores the path, which ends in a slash for a
	// folder that may not exist.
	Ignored(ctx context.Context, root, path string) (bool, error)
	// LinkedWorktree reports whether the work tree is a linked one, and returns
	// the git folder of the repository it belongs to.
	LinkedWorktree(ctx context.Context, root string) (commonDir string, linked bool, err error)
	// AddWorktree makes a linked work tree at the absolute path, holding the
	// files of the tree. A timeout of zero is the gate's default.
	AddWorktree(ctx context.Context, root, path, tree string, timeout time.Duration) error
	// RemoveWorktree removes a linked work tree and the changes in it.
	RemoveWorktree(ctx context.Context, root, path string) error
}

// Head is the commit that HEAD names, and its tree.
type Head struct {
	// Commit is the object ID of HEAD.
	Commit string
	// Tree is the tree object ID of Commit.
	Tree string
}

// Kind says how a path differs between two trees.
type Kind int

const (
	// KindAdded means the path exists only in the second tree.
	KindAdded Kind = iota + 1
	// KindChanged means the path differs between the two trees.
	KindChanged
	// KindDeleted means the path exists only in the first tree.
	KindDeleted
)

// Change is a path that differs between two trees.
type Change struct {
	// Path is the slash-separated path from the repository root.
	Path string
	// Kind says whether the path was added, changed, or deleted.
	Kind Kind
}

var (
	// ErrNotRepository is returned for a folder that is in no git work tree.
	ErrNotRepository = errors.New("not in a git repository")
	// ErrNoCommit is returned for a repository whose HEAD names no commit yet.
	ErrNoCommit = errors.New("the repository has no commit")
	// ErrNoFile is returned for a path that is not a file of the tree.
	ErrNoFile = errors.New("the tree has no such file")
)

// SubmoduleError is returned for a fingerprint of a repository with a submodule,
// or another repository inside it, that has changes of its own, which no tree of
// the outer one can show.
type SubmoduleError struct {
	// Paths lists the nested repositories with changes.
	Paths []string
}

func (e *SubmoduleError) Error() string {
	return "changes inside a submodule: " + quoted(e.Paths)
}

// UnmergedError is returned for a fingerprint while the index has unmerged paths.
type UnmergedError struct {
	// Paths lists the unmerged index entries.
	Paths []string
}

func (e *UnmergedError) Error() string {
	return "unmerged paths in the index: " + quoted(e.Paths)
}

func quoted(paths []string) string {
	q := make([]string, len(paths))
	for i, p := range paths {
		q[i] = "\"" + p + "\""
	}
	return strings.Join(q, ", ")
}

const (
	// readTimeout is the timeout of a git command (ENG-17), except for those that
	// take the repository's gate timeout.
	readTimeout = 60 * time.Second
	// gateTimeout is the gate timeout where the caller gives none (GATE-2).
	gateTimeout = 20 * time.Minute
)

// CLI runs the installed git.
type CLI struct {
	program string
	environ []string
	tempDir string
	// readTimeout and killAfter are set short by tests. A zero killAfter is
	// proc's default.
	readTimeout time.Duration
	killAfter   time.Duration
}

var _ Git = (*CLI)(nil)

// Config is what CLI takes from its caller.
type Config struct {
	// Env is the environment that git and the hooks it runs inherit, and its PATH
	// is where git is looked up.
	Env []string
	// TempDir is the absolute path of the folder for temporary files.
	TempDir string
}

// New finds git on the PATH of the environment.
func New(c Config) (*CLI, error) {
	if !filepath.IsAbs(c.TempDir) {
		return nil, errors.New("git needs an absolute folder for temporary files, not \"" + c.TempDir + "\"")
	}
	program, err := proc.LookPath("git", c.Env)
	if err != nil {
		return nil, errors.WithMessage(err, "looking for git")
	}
	return &CLI{program: program, environ: slices.Clone(c.Env), tempDir: c.TempDir, readTimeout: readTimeout}, nil
}
