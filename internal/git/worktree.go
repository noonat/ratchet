package git

import (
	"context"
	"path/filepath"
	"time"

	"github.com/noonat/ratchet/internal/errors"
)

// AddWorktree makes a linked work tree at path, with a detached HEAD at the
// repository's commit, holding the files of the tree.
func (g *CLI) AddWorktree(ctx context.Context, root, path, tree string, timeout time.Duration) error {
	if !filepath.IsAbs(path) {
		return errors.New("a work tree needs an absolute path, not \"" + path + "\"")
	}
	if err := CheckTree(tree); err != nil {
		return err
	}
	if timeout == 0 {
		timeout = gateTimeout
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTimedOut)
	defer cancel()

	_, err := g.run(ctx, command{
		dir: root, writes: true, timeout: timeout,
		args: []string{"worktree", "add", "--quiet", "--detach", "--no-checkout", path, "HEAD"},
	})
	if err != nil {
		return err
	}
	_, err = g.run(ctx, command{
		dir: path, writes: true, timeout: timeout,
		args: []string{"read-tree", "--reset", "-u", tree},
		// In a sparse repository git would leave files of the tree out. The main
		// work tree stays sparse.
		config: []string{"core.sparseCheckout=false"},
	})
	if err != nil {
		if rerr := g.RemoveWorktree(context.WithoutCancel(ctx), root, path); rerr != nil {
			return errors.WithMessage(err, "the work tree "+path+" is left, and git worktree remove --force removes it")
		}
		return err
	}
	return nil
}

// RemoveWorktree removes a linked work tree and the changes in it.
func (g *CLI) RemoveWorktree(ctx context.Context, root, path string) error {
	if !filepath.IsAbs(path) {
		return errors.New("a work tree needs an absolute path, not \"" + path + "\"")
	}
	_, err := g.run(ctx, command{dir: root, writes: true, args: []string{"worktree", "remove", "--force", path}})
	return err
}
