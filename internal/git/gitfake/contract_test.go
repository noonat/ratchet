package gitfake_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
)

// expected returns what testdata/contract.txt says that each case answers. It is
// written out, so that a fault that real git and the fake share is found too.
func expected(t *testing.T) map[string]string {
	t.Helper()
	content, err := os.ReadFile("testdata/contract.txt")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{}
	name := ""
	for line := range strings.Lines(string(content)) {
		if next, ok := strings.CutPrefix(line, "== "); ok {
			name = strings.TrimSuffix(next, "\n")
			continue
		}
		cases[name] += line
	}
	if len(cases) != len(contract) {
		t.Fatalf("testdata/contract.txt has %d cases, and there are %d", len(cases), len(contract))
	}
	return cases
}

func transcript(w *world) string { return strings.Join(w.lines, "\n") + "\n" }

func compare(t *testing.T, world func(t *testing.T) *world) {
	want := expected(t)
	for _, c := range contract {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := world(t)
			c.run(w)
			if got := transcript(w); got != want[c.name] {
				t.Errorf("answered:\n%s\nwant:\n%s", got, want[c.name])
			}
		})
	}
}

func TestRealGitAnswers(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	compare(t, func(t *testing.T) *world { return realWorld(t) })
}

func TestTheFakeAnswersAlike(t *testing.T) {
	t.Parallel()
	compare(t, func(t *testing.T) *world { return fakeWorld(t, t) })
}

// silent records that the fake refused something, for a fake whose answers a
// test changes on purpose.
type silent struct{}

func (silent) Helper()               {}
func (silent) Errorf(string, ...any) {}

// operation is the name of a method of git.Git.
type operation string

const (
	operationRoot           operation = "Root"
	operationHead           operation = "Head"
	operationFingerprint    operation = "Fingerprint"
	operationChangedPaths   operation = "ChangedPaths"
	operationFile           operation = "File"
	operationCommit         operation = "Commit"
	operationTracked        operation = "Tracked"
	operationIgnored        operation = "Ignored"
	operationLinkedWorktree operation = "LinkedWorktree"
	operationAddWorktree    operation = "AddWorktree"
	operationRemoveWorktree operation = "RemoveWorktree"
)

// changed is a git.Git that answers as another does, except in one operation.
type changed struct {
	git       git.Git
	operation operation
	// errors changes the operation's error in place of its answer.
	errors bool
}

func (c changed) answer(of operation) bool { return c.operation == of && !c.errors }

func (c changed) fail(of operation, err error) error {
	if c.operation == of && c.errors && err != nil {
		return errors.New("another error")
	}
	return err
}

func (c changed) Root(ctx context.Context, dir string) (string, error) {
	root, err := c.git.Root(ctx, dir)
	if c.answer(operationRoot) {
		root += "x"
	}
	return root, c.fail(operationRoot, err)
}

func (c changed) Head(ctx context.Context, root string) (git.Head, error) {
	head, err := c.git.Head(ctx, root)
	if c.answer(operationHead) {
		head.Commit, head.Tree = head.Tree, head.Commit
	}
	return head, c.fail(operationHead, err)
}

func (c changed) Fingerprint(ctx context.Context, root string, o git.FingerprintOptions) (string, error) {
	if c.answer(operationFingerprint) {
		o.Plan = ""
	}
	tree, err := c.git.Fingerprint(ctx, root, o)
	return tree, c.fail(operationFingerprint, err)
}

func (c changed) ChangedPaths(ctx context.Context, root, from, to string) ([]git.Change, error) {
	changes, err := c.git.ChangedPaths(ctx, root, from, to)
	if c.answer(operationChangedPaths) && len(changes) > 0 {
		changes = changes[1:]
	}
	return changes, c.fail(operationChangedPaths, err)
}

func (c changed) File(ctx context.Context, root, tree, path string) ([]byte, error) {
	content, err := c.git.File(ctx, root, tree, path)
	if c.answer(operationFile) {
		content = append(content, 'x')
	}
	return content, c.fail(operationFile, err)
}

func (c changed) Commit(ctx context.Context, root string, o git.CommitOptions) (git.CommitResult, error) {
	result, err := c.git.Commit(ctx, root, o)
	if c.answer(operationCommit) {
		result.Warnings = nil
	}
	return result, c.fail(operationCommit, err)
}

func (c changed) Tracked(ctx context.Context, root, path string) (bool, error) {
	tracked, err := c.git.Tracked(ctx, root, path)
	return tracked != c.answer(operationTracked), c.fail(operationTracked, err)
}

func (c changed) Ignored(ctx context.Context, root, path string) (bool, error) {
	ignored, err := c.git.Ignored(ctx, root, path)
	return ignored != c.answer(operationIgnored), c.fail(operationIgnored, err)
}

func (c changed) LinkedWorktree(ctx context.Context, root string) (string, bool, error) {
	common, linked, err := c.git.LinkedWorktree(ctx, root)
	return common, linked != c.answer(operationLinkedWorktree), c.fail(operationLinkedWorktree, err)
}

func (c changed) AddWorktree(ctx context.Context, root, path, tree string, timeout time.Duration) error {
	if c.answer(operationAddWorktree) {
		return nil
	}
	return c.fail(operationAddWorktree, c.git.AddWorktree(ctx, root, path, tree, timeout))
}

func (c changed) RemoveWorktree(ctx context.Context, root, path string) error {
	if c.answer(operationRemoveWorktree) {
		return nil
	}
	return c.fail(operationRemoveWorktree, c.git.RemoveWorktree(ctx, root, path))
}

// The cases find a change in any one operation of the fake, in its answer and in
// its error. With TestRealGitAnswers, which holds real git to the same lines,
// this is how a drift of the fake is found.
func TestAChangedAnswerIsFound(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-13/2")

	want := expected(t)
	operations := reflect.TypeFor[git.Git]()
	for i := range operations.NumMethod() {
		name := operation(operations.Method(i).Name)
		for _, inError := range []bool{false, true} {
			found := false
			for _, c := range contract {
				w := fakeWorld(t, silent{})
				w.git = changed{git: w.git, operation: name, errors: inError}
				c.run(w)
				if transcript(w) != want[c.name] {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("no case finds %s changed (in its error: %v)", name, inError)
			}
		}
	}
}
