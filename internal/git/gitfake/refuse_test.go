package gitfake_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/git/gitfake"
	"github.com/noonat/ratchet/internal/testutil"
)

// recorder is a test that keeps what failed it.
type recorder struct {
	failures []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

// A test that asks for what the fake does not model is failed, and gets an error
// too, so that the code under test goes no further.
func TestWhatIsNotModeledFailsTheTest(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-13/3")

	// Each sets up a work tree with a commit of "a", and asks.
	cases := map[string]func(w *world, root string) error{
		"a folder that was not declared": func(w *world, _ string) error {
			w.mkdir("elsewhere")
			_, err := w.git.Root(w.ctx, w.path("elsewhere"))
			return err
		},
		"an operation in a folder that was not declared": func(w *world, _ string) error {
			_, err := w.git.Head(w.ctx, w.path("elsewhere"))
			return err
		},
		"a root below the root": func(w *world, _ string) error {
			w.mkdir("repo/dir")
			_, err := w.git.Head(w.ctx, w.path("repo/dir"))
			return err
		},
		"a .git below the root": func(w *world, root string) error {
			w.mkdir("repo/other/.git")
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"a .git on the way to the root": func(w *world, _ string) error {
			w.mkdir("repo/other/.git")
			_, err := w.git.Root(w.ctx, w.path("repo/other"))
			return err
		},
		"a .gitignore": func(w *world, root string) error {
			w.write("repo/.gitignore", "x\n")
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"a .gitattributes": func(w *world, root string) error {
			w.write("repo/dir/.gitattributes", "x\n")
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"a named pipe": func(w *world, root string) error {
			w.check(syscall.Mkfifo(w.path("repo/pipe"), 0o600))
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"a commit of a named pipe": func(w *world, root string) error {
			w.check(syscall.Mkfifo(w.path("repo/pipe"), 0o600))
			_, err := w.git.Commit(w.ctx, root, git.CommitOptions{Paths: []string{"pipe"}, Message: "m"})
			return err
		},
		"an inner repository that was emptied": func(w *world, root string) error {
			w.committed("repo/inner", "b", "1")
			w.remove("repo/inner")
			w.mkdir("repo/inner")
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"an inner repository with no commit": func(w *world, root string) error {
			w.init("repo/inner", "b", "1")
			_, err := w.git.Fingerprint(w.ctx, root, git.FingerprintOptions{})
			return err
		},
		"a commit of a path in an inner repository": func(w *world, root string) error {
			w.committed("repo/inner", "b", "1")
			_, err := w.git.Commit(w.ctx, root, git.CommitOptions{Paths: []string{"inner/b"}, Message: "m"})
			return err
		},
		"a path past a link": func(w *world, root string) error {
			w.mkdir("repo/dir")
			w.link("dir", "repo/to-dir")
			_, err := w.git.Ignored(w.ctx, root, "to-dir/b")
			return err
		},
		// Real git leaves the sides of the file in the index, beside the folder.
		"a commit of a folder where an unmerged file is": func(w *world, root string) error {
			w.repo.unmerge(root, "a")
			w.remove("repo/a")
			w.write("repo/a/y", "1")
			_, err := w.git.Commit(w.ctx, root, git.CommitOptions{Paths: []string{"a"}, Message: "m"})
			return err
		},
		"a commit of a file where a folder holds an unmerged one": func(w *world, root string) error {
			w.write("repo/d/x", "1")
			w.repo.commitAll(root)
			w.repo.unmerge(root, "d/x")
			w.remove("repo/d")
			w.write("repo/d", "1")
			_, err := w.git.Commit(w.ctx, root, git.CommitOptions{Paths: []string{"d"}, Message: "m"})
			return err
		},
		"a work tree inside another": func(w *world, root string) error {
			head, err := w.git.Head(w.ctx, root)
			w.check(err)
			return w.git.AddWorktree(w.ctx, root, w.path("repo/linked"), head.Tree, 0)
		},
	}
	for name, ask := range cases {
		r := &recorder{}
		w := fakeWorld(t, r)
		err := ask(w, w.committed("repo", "a", "1"))
		if !errors.Is(err, gitfake.ErrNotModeled) {
			t.Errorf("%s: %v", name, err)
		}
		if len(r.failures) != 1 || !strings.Contains(r.failures[0], "does not model") {
			t.Errorf("%s: failed the test with %q", name, r.failures)
		}
	}
}

func TestAnIgnorePatternThatIsNotModeled(t *testing.T) {
	t.Parallel()

	for _, pattern := range []string{"*.log", "a?", "[ab]", `a\b`, "!kept", "/rooted"} {
		r := &recorder{}
		w := fakeWorld(t, r)
		root := w.committed("repo", "a", "1")
		w.repo.ignore(root, pattern)
		if len(r.failures) != 1 {
			t.Errorf("%s: failed the test with %q", pattern, r.failures)
		}
	}
}

// A method that sets up a test fails it when it is given what cannot be.
func TestSetupMistakesFailTheTest(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	r := &recorder{}
	fake := gitfake.New(r)
	fake.Init(filepath.Join(dir, "absent"))
	fake.Init(dir)
	fake.Init(dir)
	for _, setup := range []func(){
		func() { fake.CommitAll(dir + "/no") },
		func() { fake.Stage(dir+"/no", "a") },
		func() { fake.Untrack(dir+"/no", "a") },
		func() { fake.Unmerge(dir+"/no", "a") },
		func() { fake.Ignore(dir+"/no", "a") },
		func() { fake.RefuseCommit(dir+"/no", "") },
		func() {
			// A file that the fake cannot model stops the commit of the setup.
			if err := os.WriteFile(filepath.Join(dir, ".gitignore"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if id := fake.CommitAll(dir); id != "" {
				t.Errorf("committed %s", id)
			}
		},
	} {
		before := len(r.failures)
		setup()
		if len(r.failures) == before {
			t.Errorf("failures %q", r.failures)
		}
	}
	// Two for Init, one for each mistake, and two for the .gitignore.
	if len(r.failures) != 10 {
		t.Errorf("failures %q", r.failures)
	}
}
