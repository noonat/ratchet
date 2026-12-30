package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestAFingerprintLeavesTheRepositoryAsItWas(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/1")

	r := newRepo(t, "staged", "1", "edited", "1", "deleted", "1", "same", "1")
	r.write("staged", "2")
	r.run("add", "staged")
	r.write("edited", "2")
	r.remove("deleted")
	r.write("untracked", "2")
	// A file whose time changed makes a plain git status rewrite the index.
	if err := os.Chtimes(r.path("same"), old, old); err != nil {
		t.Fatal(err)
	}
	head, status, index := r.head(), r.status(), r.read(".git/index")

	r.fingerprint(FingerprintOptions{})

	if r.read(".git/index") != index {
		t.Error("the index file's bytes changed")
	}
	if got := r.status(); got != status {
		t.Errorf("status changed from %q to %q", status, got)
	}
	if got := r.head(); got != head {
		t.Errorf("HEAD moved from %s to %s", head, got)
	}
	r.emptied()
}

func TestAFingerprintFollowsTheFiles(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/2")

	r := newRepo(t, "a", "1", "b", "1", ".gitignore", "ignored\n")
	first := r.fingerprint(FingerprintOptions{})
	if want := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}")); first != want {
		t.Errorf("a clean work tree is %s, want HEAD's tree %s", first, want)
	}
	differs := func(what string, change, undo func()) {
		t.Helper()
		change()
		if r.fingerprint(FingerprintOptions{}) == first {
			t.Errorf("%s left the fingerprint as it was", what)
		}
		undo()
		if got := r.fingerprint(FingerprintOptions{}); got != first {
			t.Errorf("undoing %s gives %s, not %s", what, got, first)
		}
	}
	differs("editing a tracked file", func() { r.write("a", "2") }, func() { r.write("a", "1") })
	differs("adding an untracked file", func() { r.write("sub/new", "1") }, func() { r.remove("sub") })
	differs("deleting a tracked file", func() { r.remove("b") }, func() { r.write("b", "1") })

	r.write("ignored", "1")
	if got := r.fingerprint(FingerprintOptions{}); got != first {
		t.Error("an ignored file changed the fingerprint")
	}
}

func TestAFingerprintLeavesOutThePlanAndTemporaryFiles(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "CON-7/3")

	// The plan and one temporary file are tracked.
	const plan, temporary = "plans/a plan.md", "sub/.x.ratchet-AAAAAAAAAAAAAAAAAAAAAAAAAA.tmp"
	r := newRepo(t, plan, "1", temporary, "1", "a", "1")
	o := FingerprintOptions{Plan: r.path(plan)}
	first := r.fingerprint(o)

	r.write(plan, "2")
	r.write(temporary, "2")
	r.write(".y.ratchet-BBBBBBBBBBBBBBBBBBBBBBBBBB.tmp", "1")
	r.write("plans/.a plan.md.ratchet-CCCCCCCCCCCCCCCCCCCCCCCCCC.tmp", "1")
	if got := r.fingerprint(o); got != first {
		t.Error("the plan or a temporary file changed the fingerprint")
	}
	// One that another process is writing is not read.
	if os.Getuid() != 0 {
		r.write(".locked.ratchet-EEEEEEEEEEEEEEEEEEEEEEEEEE.tmp", "1")
		if err := os.Chmod(r.path(".locked.ratchet-EEEEEEEEEEEEEEEEEEEEEEEEEE.tmp"), 0); err != nil {
			t.Fatal(err)
		}
		if got := r.fingerprint(o); got != first {
			t.Error("a temporary file changed the fingerprint")
		}
		r.remove(".locked.ratchet-EEEEEEEEEEEEEEEEEEEEEEEEEE.tmp")
	}
	// The repository can ignore temporary files itself.
	r.write(".gitignore", "*.tmp\n")
	ignoring := r.fingerprint(o)
	r.write(".z.ratchet-DDDDDDDDDDDDDDDDDDDDDDDDDD.tmp", "1")
	if got := r.fingerprint(o); got != ignoring {
		t.Error("an ignored temporary file changed the fingerprint")
	}
	for _, p := range []string{plan, temporary} {
		if _, err := r.git.File(t.Context(), r.dir, first, p); !errors.Is(err, ErrNoFile) {
			t.Errorf("the tree has %s: %v", p, err)
		}
	}
	r.remove(".gitignore")

	// The same plan reached through a link.
	link := filepath.Join(resolved(t), "link")
	if err := os.Symlink(r.dir, link); err != nil {
		t.Fatal(err)
	}
	if got := r.fingerprint(FingerprintOptions{Plan: filepath.Join(link, plan)}); got != first {
		t.Error("a plan reached through a link was not left out")
	}
	linked := filepath.Join(resolved(t), "plan.md")
	if err := os.Symlink(r.path(plan), linked); err != nil {
		t.Fatal(err)
	}
	if got := r.fingerprint(FingerprintOptions{Plan: linked}); got != first {
		t.Error("a link to the plan did not leave it out")
	}
	// Without a plan, or with one elsewhere, the file counts.
	if r.fingerprint(FingerprintOptions{}) == first {
		t.Error("with no plan given, the file was left out")
	}
	if r.fingerprint(FingerprintOptions{Plan: filepath.Join(resolved(t), plan)}) == first {
		t.Error("a plan outside the work tree left the file out")
	}
}

// withSubmodule returns a repository with the submodule sub.
func withSubmodule(t *testing.T) *repo {
	t.Helper()
	source := newRepo(t, "inner", "1")
	r := newRepo(t, "a", "1")
	r.run("-c", "protocol.file.allow=always", "submodule", "add", "-q", source.dir, "sub")
	r.run("commit", "-q", "-m", "add the submodule")
	return r
}

func TestARepositoryWithAModifiedSubmoduleHasNoFingerprint(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/3")

	refused := func(t *testing.T, r *repo, path string) {
		t.Helper()
		tree, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{})
		var changed *SubmoduleError
		if !errors.As(err, &changed) || tree != "" || !slices.Equal(changed.Paths, []string{path}) {
			t.Errorf("fingerprint %q: %v", tree, err)
		}
		r.emptied()
	}
	t.Run("an edited file", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		r.fingerprint(FingerprintOptions{})
		r.write("sub/inner", "2")
		refused(t, r, "sub")
	})
	t.Run("an untracked file, with configuration that hides it", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		r.run("config", "submodule.sub.ignore", "all")
		r.run("config", "status.showUntrackedFiles", "no")
		r.run("-C", "sub", "config", "status.showUntrackedFiles", "no")
		r.write("sub/new", "1")
		refused(t, r, "sub")
	})
	t.Run("files where no submodule is checked out", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		r.run("submodule", "deinit", "-q", "-f", "sub")
		r.fingerprint(FingerprintOptions{})
		r.write("sub/stray", "1")
		refused(t, r, "sub")
	})
	t.Run("another repository that is not a submodule", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		inner := open(t, r.path("inner"))
		if err := os.Mkdir(inner.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		inner.run("init", "-q")
		inner.write("f", "1")
		inner.run("add", "f")
		inner.run("commit", "-q", "-m", "inner")
		clean := r.fingerprint(FingerprintOptions{})
		inner.write("f", "2")
		refused(t, r, "inner")
		inner.run("commit", "-q", "-a", "-m", "two")
		if r.fingerprint(FingerprintOptions{}) == clean {
			t.Error("a new commit in the inner repository left the fingerprint as it was")
		}
	})
	for _, mark := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run("an edit its index says to pass over, "+mark, func(t *testing.T) {
			t.Parallel()
			r := withSubmodule(t)
			r.run("-C", "sub", "update-index", mark, "inner")
			r.write("sub/inner", "2")
			refused(t, r, "sub")
		})
	}
	t.Run("an unmerged submodule", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		blob := strings.TrimSpace(r.run("-C", "sub", "rev-parse", "HEAD:inner"))
		stages := r.path("stages")
		r.write("stages", "100644 "+blob+" 1\tother\n100644 "+blob+" 2\tother\n")
		r.runIn(stages, "-C", "sub", "update-index", "--index-info")
		r.remove("stages")
		refused(t, r, "sub")
	})
	t.Run("a new commit, where .gitmodules says to ignore the submodule", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		r.run("config", "-f", ".gitmodules", "submodule.sub.ignore", "all")
		r.run("commit", "-q", "-a", "-m", "ignore the submodule")
		first := r.fingerprint(FingerprintOptions{})
		r.write("sub/inner", "2")
		r.run("-C", "sub", "commit", "-q", "-a", "-m", "two")
		if r.fingerprint(FingerprintOptions{}) == first {
			t.Error("the fingerprint did not change")
		}
	})
	t.Run("a new commit in the submodule changes the tree", func(t *testing.T) {
		t.Parallel()
		r := withSubmodule(t)
		r.run("config", "submodule.sub.ignore", "all")
		r.run("config", "diff.ignoreSubmodules", "all")
		first := r.fingerprint(FingerprintOptions{})
		r.write("sub/inner", "2")
		r.run("-C", "sub", "commit", "-q", "-a", "-m", "two")
		second := r.fingerprint(FingerprintOptions{})
		if second == first {
			t.Error("the fingerprint did not change")
		}
		changes, err := r.git.ChangedPaths(t.Context(), r.dir, first, second)
		if err != nil || !slices.Equal(changes, []Change{{
			Path: "sub",
			Kind: KindChanged,
		}}) {
			t.Errorf("changes %v: %v", changes, err)
		}
	})
}

func TestAFingerprintThatCannotBeTaken(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	refused := func(t *testing.T, r *repo) error {
		t.Helper()
		tree, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{})
		if err == nil || tree != "" {
			t.Fatalf("fingerprint %q: %v", tree, err)
		}
		r.emptied()
		return err
	}
	t.Run("outside git", func(t *testing.T) {
		t.Parallel()
		r := open(t, resolved(t))
		if err := refused(t, r); !errors.Is(err, ErrNotRepository) {
			t.Error(err)
		}
	})
	t.Run("no commit", func(t *testing.T) {
		t.Parallel()
		r := emptyRepo(t)
		r.write("a", "1")
		if err := refused(t, r); !errors.Is(err, ErrNoCommit) {
			t.Error(err)
		}
	})
	t.Run("a folder that is missing", func(t *testing.T) {
		t.Parallel()
		r := open(t, filepath.Join(resolved(t), "absent"))
		err := refused(t, r)
		if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrNotRepository) {
			t.Error(err)
		}
	})
	t.Run("a bare repository", func(t *testing.T) {
		t.Parallel()
		r := open(t, resolved(t))
		r.run("init", "-q", "--bare")
		if err := refused(t, r); errors.Is(err, ErrNotRepository) {
			t.Error(err)
		}
	})
	t.Run("a broken HEAD", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.write(".git/refs/heads/main", "garbage\n")
		err := refused(t, r)
		if errors.Is(err, ErrNoCommit) || errors.Is(err, ErrNotRepository) {
			t.Error(err)
		}
	})
	t.Run("a branch that names a missing commit", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.write(".git/refs/heads/main", strings.Repeat("1", 40)+"\n")
		if err := refused(t, r); errors.Is(err, ErrNoCommit) {
			t.Error(err)
		}
	})
	t.Run("an unmerged index", func(t *testing.T) {
		t.Parallel()
		testutil.Covers(t, "GATE-8/4")
		r := newRepo(t, "a b", "1\n", "c", "1\n")
		r.run("checkout", "-q", "-b", "other")
		r.write("a b", "2\n")
		r.run("commit", "-q", "-a", "-m", "other")
		r.run("checkout", "-q", "main")
		r.write("a b", "3\n")
		r.run("commit", "-q", "-a", "-m", "main")
		// The merge is meant to fail.
		if _, err := r.git.run(t.Context(), command{dir: r.dir, writes: true, args: []string{"merge", "other"}}); err == nil {
			t.Fatal("the merge did not conflict")
		}
		index := r.read(".git/index")
		err := refused(t, r)
		var unmerged *UnmergedError
		if !errors.As(err, &unmerged) || !slices.Equal(unmerged.Paths, []string{"a b"}) {
			t.Error(err)
		}
		if r.read(".git/index") != index {
			t.Error("the index changed")
		}
	})
	t.Run("a folder that cannot be read", func(t *testing.T) {
		t.Parallel()
		if os.Getuid() == 0 {
			t.Skip("root reads any folder")
		}
		r := newRepo(t, "a", "1")
		r.write("locked/f", "1")
		if err := os.Chmod(r.path("locked"), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(r.path("locked"), 0o700) })
		_ = refused(t, r)
	})
	t.Run("a temporary folder inside the work tree", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.write("tmp/.keep", "")
		r.git = newCLI(t, r.path("tmp"))
		if _, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{}); err == nil || !strings.Contains(err.Error(), "inside the work tree") {
			t.Error(err)
		}
	})
}

// An add passes over entries with these marks, which would leave an edit out of
// the tree.
func TestAFingerprintSeesAFileTheIndexSaysToPassOver(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/5")

	for _, mark := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "a", "1")
			// New entries would get the first mark again.
			r.run("config", "core.ignoreStat", "true")
			r.run("update-index", mark, "a")
			first := r.fingerprint(FingerprintOptions{})
			r.write("a", "2")
			flags := r.run("ls-files", "-v")
			if r.fingerprint(FingerprintOptions{}) == first {
				t.Error("an edit left the fingerprint as it was")
			}
			if got := r.run("ls-files", "-v"); got != flags {
				t.Errorf("the index's marks changed from %q to %q", flags, got)
			}
		})
	}
	t.Run("a sparse checkout", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "in/f", "1", "out/g", "2")
		head := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))
		r.run("sparse-checkout", "set", "in")
		if exists(t, r.path("out/g")) {
			t.Fatal("the file is still on disk")
		}
		if got := r.fingerprint(FingerprintOptions{}); got != head {
			t.Errorf("a clean sparse checkout is %s, want %s", got, head)
		}
		r.write("out/new", "1")
		if r.fingerprint(FingerprintOptions{}) == head {
			t.Error("a new file outside the checkout's folders is not in the tree")
		}
	})
}

// The user's configuration does not change what a fingerprint sees.
func TestAFingerprintUnderConfigurationThatWouldChangeIt(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	t.Run("a file system monitor that reports no change", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		monitor := filepath.Join(resolved(t), "monitor")
		testutil.WriteScript(t, monitor, "#!/bin/sh\nprintf 'token\\0'\n")
		r.run("config", "core.fsmonitor", monitor)
		r.run("update-index", "--fsmonitor")
		r.run("status")
		first := r.fingerprint(FingerprintOptions{})
		r.write("a", "22")
		if got := r.run("status", "--porcelain"); got != "" {
			t.Skipf("git did not believe the monitor: %q", got)
		}
		if r.fingerprint(FingerprintOptions{}) == first {
			t.Error("an edit left the fingerprint as it was")
		}
	})
	// Each edit keeps the size and the time of change, and differs in one thing
	// that the setting leaves out.
	for _, tt := range []struct {
		setting string
		value   string
		edit    func(r *repo)
	}{
		{
			setting: "core.trustctime",
			value:   "false",
			edit: func(r *repo) {
				// Git compares the ctime in whole seconds.
				written := time.Now()
				testutil.Wait(t, func() (string, bool) { return "the same second", time.Since(written) > time.Second })
				r.write("a", "2")
			},
		},
		{
			setting: "core.checkStat",
			value:   "minimal",
			edit: func(r *repo) {
				r.write("other", "2")
				if err := os.Rename(r.path("other"), r.path("a")); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tt.setting, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			r := newRepo(t, "a", "1")
			if err := os.Chtimes(r.path("a"), old, old); err != nil {
				t.Fatal(err)
			}
			r.run("add", "a")
			r.run("config", tt.setting, tt.value)
			first := r.fingerprint(FingerprintOptions{})
			tt.edit(r)
			if err := os.Chtimes(r.path("a"), old, old); err != nil {
				t.Fatal(err)
			}
			if got := r.run("status", "--porcelain"); got != "" {
				t.Skipf("git saw the edit: %q", got)
			}
			if r.fingerprint(FingerprintOptions{}) == first {
				t.Error("an edit left the fingerprint as it was")
			}
		})
	}
	t.Run("a split index", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.run("config", "core.splitIndex", "true")
		r.write("b", "1")
		before, err := filepath.Glob(r.path(".git/sharedindex.*"))
		if err != nil {
			t.Fatal(err)
		}
		r.fingerprint(FingerprintOptions{})
		after, err := filepath.Glob(r.path(".git/sharedindex.*"))
		if err != nil || !slices.Equal(before, after) {
			t.Errorf("shared indexes went from %v to %v: %v", before, after, err)
		}
	})
	t.Run("safecrlf", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.run("config", "core.autocrlf", "input")
		r.run("config", "core.safecrlf", "true")
		r.write("b", "1\r\n")
		tree := r.fingerprint(FingerprintOptions{})
		// The conversion itself is the repository's, and is kept.
		if got, err := r.git.File(t.Context(), r.dir, tree, "b"); err != nil || string(got) != "1\n" {
			t.Errorf("the file in the tree is %q: %v", got, err)
		}
	})
	t.Run("a hook that runs when an index is written", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		ran := filepath.Join(resolved(t), "ran")
		dir := r.path(".git/hooks")
		testutil.WriteScript(t, filepath.Join(dir, "post-index-change"), "#!/bin/sh\n[ $# -gt 0 ] && echo >>'"+ran+"'\nexit 0\n")
		r.run("config", "core.hooksPath", dir)
		r.write("b", "1")
		r.fingerprint(FingerprintOptions{})
		if exists(t, ran) {
			t.Error("the hook ran")
		}
	})
	t.Run("the caller's pathspec and repository variables", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		other := newRepo(t, "z", "1")
		r.git = newCLI(
			t,
			r.temp,
			"GIT_LITERAL_PATHSPECS=1",
			"GIT_ICASE_PATHSPECS=1",
			"GIT_DIR="+other.path(".git"),
			"GIT_WORK_TREE="+other.dir,
			"GIT_INDEX_FILE="+other.path(".git/index"),
		)
		first := r.fingerprint(FingerprintOptions{})
		r.write("b", "1")
		tree := r.fingerprint(FingerprintOptions{})
		if _, err := r.git.File(t.Context(), r.dir, tree, "b"); err != nil || tree == first {
			t.Errorf("the file is not in the tree: %v", err)
		}
	})
}

func TestAFingerprintCoversTheWholeWorkTree(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1", "sub/b", "1")
	r.write("a", "2")
	want := r.fingerprint(FingerprintOptions{})
	got, err := r.git.Fingerprint(t.Context(), r.path("sub"), FingerprintOptions{})
	if err != nil || got != want {
		t.Errorf("from a folder below the root: %s, want %s: %v", got, want, err)
	}

	t.Run("with no index", func(t *testing.T) {
		t.Parallel()
		// A tracked file that is also ignored is known only as tracked.
		r := newRepo(t, "kept", "1")
		r.write(".gitignore", "kept\n")
		r.run("add", ".gitignore")
		r.run("commit", "-q", "-m", "ignore")
		r.remove(".git/index")
		want := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))
		if got := r.fingerprint(FingerprintOptions{}); got != want {
			t.Errorf("fingerprint %s, want %s", got, want)
		}
		if exists(t, r.path(".git/index")) {
			t.Error("an index was written")
		}
	})
}

// Ratchet runs in linked work trees, where .git is a file and the index is
// elsewhere.
func TestALinkedWorktree(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	main := newRepo(t, "a", "1")
	r := open(t, filepath.Join(resolved(t), "linked"))
	main.run("worktree", "add", "-q", "-b", "work", r.dir)
	if info, err := os.Lstat(r.path(".git")); err != nil || info.IsDir() {
		t.Fatalf(".git is not a file: %v", err)
	}

	common, linked, err := r.git.LinkedWorktree(t.Context(), r.dir)
	if err != nil || !linked || common != main.path(".git") {
		t.Errorf("common %q, linked %v: %v", common, linked, err)
	}
	common, linked, err = main.git.LinkedWorktree(t.Context(), main.dir)
	if err != nil || linked || common != main.path(".git") {
		t.Errorf("main: common %q, linked %v: %v", common, linked, err)
	}

	r.write("staged", "1")
	r.run("add", "staged")
	r.write("b", "1")
	index := strings.TrimSpace(r.run("rev-parse", "--path-format=absolute", "--git-path", "index"))
	before, status := r.readFile(index), r.status()
	tree := r.fingerprint(FingerprintOptions{})
	for _, name := range []string{"a", "b", "staged"} {
		if _, err := r.git.File(t.Context(), r.dir, tree, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if r.readFile(index) != before || r.status() != status {
		t.Error("the linked work tree's index or status changed")
	}

	result, err := r.git.Commit(t.Context(), r.dir, CommitOptions{Paths: []string{"b"}, Message: "b"})
	if err != nil || result.Commit != r.head() || result.Warnings != nil {
		t.Errorf("commit %+v: %v", result, err)
	}
}

func TestACopiedIndexKeepsItsTime(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("index"), 0o600); err != nil {
		t.Fatal(err)
	}
	when := old.Add(123456789 * time.Nanosecond)
	if err := os.Chtimes(from, when, when); err != nil {
		t.Fatal(err)
	}
	if err := copyWithTime(from, to); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(to)
	info, serr := os.Stat(to)
	if err != nil || serr != nil || string(content) != "index" || !info.ModTime().Equal(when) {
		t.Errorf("copy %q at %v: %v %v", content, info.ModTime(), err, serr)
	}
}

// countingFilter makes git run a filter on each .f file that it reads, which
// records the file's content.
func (r *repo) countingFilter() (log string) {
	r.t.Helper()
	log = filepath.Join(resolved(r.t), "filtered")
	r.run("config", "filter.count.clean", "tee -a '"+log+"'")
	r.write(".gitattributes", "*.f filter=count\n")
	return log
}

func TestAFingerprintDoesNotReadUnchangedFilesAgain(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "seed", "1")
	log := r.countingFilter()
	for _, name := range []string{"a.f", "b.f"} {
		r.write(name, name+"\n")
		// A file as new as the index is read again whatever its entry says.
		if err := os.Chtimes(r.path(name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	r.run("add", "-A")
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}

	r.fingerprint(FingerprintOptions{})
	if exists(t, log) {
		t.Errorf("unchanged files were read: %q", r.readFile(log))
	}
	r.write("b.f", "edited\n")
	r.fingerprint(FingerprintOptions{})
	// Git reads an edited file twice.
	got := strings.Fields(r.readFile(log))
	if len(got) == 0 || slices.ContainsFunc(got, func(s string) bool { return s != "edited" }) {
		t.Errorf("read %q, want only the edited file", got)
	}
}

// slowFilter makes git wait while it reads a .f file, after it says that it has
// started.
func (r *repo) slowFilter() (ready string) {
	r.t.Helper()
	ready = filepath.Join(resolved(r.t), "ready")
	r.run("config", "filter.slow.clean", "echo >'"+ready+"'; exec sleep 30")
	r.write(".gitattributes", "*.f filter=slow\n")
	r.write("a.f", "1\n")
	return ready
}

func TestAStoppedFingerprintLeavesNothing(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	t.Run("canceled", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "seed", "1")
		ready := r.slowFilter()
		index := r.read(".git/index")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			tree, err := r.git.Fingerprint(ctx, r.dir, FingerprintOptions{})
			if tree != "" {
				t.Errorf("a canceled fingerprint gave %s", tree)
			}
			done <- err
		}()
		line(t, ready)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		r.emptied()
		if r.read(".git/index") != index || exists(t, r.path(".git/index.lock")) {
			t.Error("the repository's index was touched")
		}
	})
	t.Run("timed out", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "seed", "1")
		r.slowFilter()
		// The timeout is the gate's, and not the shorter one of a read.
		r.git.readTimeout = 10 * time.Second
		tree, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{Timeout: 700 * time.Millisecond})
		var failed *CommandError
		if tree != "" || !errors.As(err, &failed) || failed.Result.End != proc.EndTimedOut || !strings.Contains(err.Error(), "timed out") {
			t.Errorf("fingerprint %q: %v", tree, err)
		}
		r.emptied()
	})
}

// Git compares times in whole seconds, and protects an entry that could have
// been edited in the second its index was written, but not one that is marked.
func TestAMarkedFileEditedInTheSecondItWasAdded(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, mark := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(mark, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			r := newRepo(t, "a", "1")
			head := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))
			testutil.Wait(t, func() (string, bool) { return "late in a second", time.Now().Nanosecond() < 300_000_000 })
			r.write("a", "1")
			r.run("add", "a")
			r.run("update-index", mark, "a")
			added := time.Now().Unix()
			r.write("a", "2")
			// The index is written again in a later second, by a command that
			// reads every entry, as a status or an add of everything does.
			testutil.Wait(t, func() (string, bool) { return "the same second", time.Now().Unix() > added })
			r.write("b", "1")
			r.run("add", "-A")

			tree := r.fingerprint(FingerprintOptions{})
			if content, err := r.git.File(t.Context(), r.dir, tree, "a"); err != nil || string(content) != "2" || tree == head {
				t.Errorf("the tree has %q: %v", content, err)
			}
		})
	}
}

// The git that adds the files asks each submodule for its status, which must not
// write the submodule's index.
func TestAFingerprintLeavesASubmodulesIndexAsItWas(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/6")

	r := withSubmodule(t)
	index := strings.TrimSpace(r.run("-C", "sub", "rev-parse", "--path-format=absolute", "--git-path", "index"))
	// A file whose time changed makes a plain git status rewrite the index.
	if err := os.Chtimes(r.path("sub/inner"), old, old); err != nil {
		t.Fatal(err)
	}
	before := r.readFile(index)
	r.fingerprint(FingerprintOptions{})
	if r.readFile(index) != before {
		t.Error("the submodule's index file's bytes changed")
	}
}
