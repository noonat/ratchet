package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

// A hook inherits the reflog action of the commit, so what it resets, stashes or
// checks out has the action too, and none of that is the commit.
func TestAHookThatWritesTheReflog(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, script := range []string{
		"git reset -q --soft HEAD", "git stash -q && git stash pop -q", "git reset -q", "git checkout -q main",
	} {
		for _, code := range []string{"0", "1"} {
			t.Run(script+" and exit "+code, func(t *testing.T) {
				t.Parallel()
				// The old HEAD has a parent too, as most do.
				r := newRepo(t, "a", "0")
				r.write("a", "1")
				r.run("commit", "-q", "-a", "-m", "second")
				r.hook("pre-commit", script+"\nexit "+code)
				r.write("a", "2")
				before := r.head()
				unchanged := r.refusal()
				result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
				after := r.head()
				// A stash and a reset change the index themselves.
				if code == "1" && !strings.Contains(script, "stash") && script != "git reset -q" {
					unchanged()
				}
				switch {
				case code == "1" && (err == nil || errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" || after != before):
					t.Errorf("a refused commit: %+v, %v", result, err)
				case code == "0" && (err != nil || after == before || result.Commit != after || len(result.Warnings) > 0):
					t.Errorf("a commit at %s: %+v, %v", after, result, err)
				}
			})
		}
	}
}

// A commit that a hook makes on the old HEAD looks like the call's. It is taken
// for it only when it holds the named paths as they are.
func TestAHookThatMakesACommitOfItsOwn(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, c := range []struct {
		name string
		tree string
		exit string
		held bool
	}{
		{
			name: "with nothing, and refuses",
			tree: "HEAD^{tree}",
			exit: "1",
			held: false,
		},
		{
			name: "with nothing",
			tree: "HEAD^{tree}",
			exit: "0",
			held: false,
		},
		// The index a hook sees holds the named paths.
		{
			name: "with the paths, and refuses",
			tree: "$(git write-tree)",
			exit: "1",
			held: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "a", "1")
			// A commit made as git commit makes one, under the action the hook
			// inherits.
			r.hook("pre-commit", "new=$(git commit-tree "+c.tree+" -p HEAD -m own)\n"+
				"git update-ref -m \"$GIT_REFLOG_ACTION: own\" HEAD \"$new\"\nexit "+c.exit)
			r.write("a", "2")
			r.write("new", "1")
			before := r.head()
			result, err := r.commit(CommitOptions{Paths: []string{"a", "new"}, Message: "m"})
			if r.head() == before {
				t.Fatalf("the hook made no commit: %v", err)
			}
			if !c.held {
				if !errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" {
					t.Errorf("%+v, %v", result, err)
				}
				return
			}
			if err != nil || result.Commit != r.head() || len(result.Warnings) != 1 {
				t.Errorf("%+v, %v", result, err)
			}
		})
	}
}

// With its entry gone from the reflog, a commit that git was stopped after
// cannot be told from none.
func TestACommitWhoseReflogEntryIsGone(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	r.hook("post-commit", "git reflog expire --expire=now --all\nexec sleep 30")
	r.write("new", "2")
	before := r.head()
	result, err := r.commit(CommitOptions{Paths: []string{"new"}, Message: "m", Timeout: 2 * time.Second})
	if !errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" {
		t.Errorf("%+v, %v", result, err)
	}
	if r.head() == before || r.status() != "" {
		t.Errorf("the index lost what was committed: %q", r.status())
	}
}

// The commit is found however many entries a hook writes after it, and also from
// HEAD when the reflog is gone and git exited 0.
func TestACommitUnderMoreEntries(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// The other action keeps these from running the hooks again.
	const own = "export GIT_REFLOG_ACTION=own\ngit commit -q --allow-empty -m own\n"
	for name, script := range map[string]string{
		"many entries": readScript(t, "testdata/many-entries.sh"),
		"no entries":   own + "git reflog expire --expire=now --all",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "a", "1")
			r.hook("post-commit", script)
			r.write("a", "2")
			result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
			if want := strings.TrimSpace(r.run("rev-parse", "HEAD^")); err != nil || result.Commit != want {
				t.Errorf("returned %s, want %s: %v", result.Commit, want, err)
			}
		})
	}
}

// An add that fails on one path has made entries for the others.
func TestAnAddThatFailsPartWay(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	r.write(".git/info/exclude", "skipped\n")
	r.write("good", "1")
	r.write("skipped", "1")
	unchanged := r.refusal()
	if _, err := r.commit(CommitOptions{Paths: []string{"good", "skipped"}, Message: "m"}); err == nil {
		t.Fatal("no error")
	}
	unchanged()
}

func TestACommitOfAPathMarkedSkipWorktree(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1", "b", "1")
	r.run("update-index", "--skip-worktree", "a")
	r.write("a", "2")
	r.write("b", "2")
	result, err := r.commit(CommitOptions{Paths: []string{"a", "b"}, Message: "m"})
	if err != nil || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], `skip-worktree: "a"`) {
		t.Errorf("%+v, %v", result, err)
	}
	if got := r.committed(); !slices.Equal(got, []string{"M b"}) {
		t.Errorf("committed %q", got)
	}

	// The same holds for one under a named folder.
	r = newRepo(t, "dir/a", "1", "dir/b", "1")
	r.run("update-index", "--skip-worktree", "dir/a")
	r.write("dir/a", "2")
	r.write("dir/b", "2")
	result, err = r.commit(CommitOptions{Paths: []string{"dir"}, Message: "m"})
	if err != nil || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], `skip-worktree: "dir/a"`) {
		t.Errorf("%+v, %v", result, err)
	}
}

// A new file outside a sparse checkout's folders is committed when it is named.
func TestACommitOfANewFileOutsideTheSparseFolders(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "in/a", "1", "out/b", "1")
	r.run("sparse-checkout", "set", "in")
	r.write("out/new", "1")
	if _, err := r.commit(CommitOptions{Paths: []string{"out/new"}, Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if got := r.committed(); !slices.Equal(got, []string{"A out/new"}) {
		t.Errorf("committed %q", got)
	}
}

// A warning names the lock that is left, as an error does.
func TestAWarningNamesALockThatIsLeft(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	// The hook's parent is the git that is committing, which this test started.
	r.hook("post-commit", "touch .git/index.lock\nkill -KILL $PPID")
	r.write("a", "2")
	result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
	if err != nil || result.Commit != r.head() || len(result.Warnings) != 2 ||
		!strings.Contains(result.Warnings[1], "index.lock exists") {
		t.Errorf("%+v, %v", result, err)
	}
}

// Every command but a commit is run with the settings that keep the user's
// configuration from changing an answer, and a commit with those that keep a
// stale cache from changing what it commits.
func TestTheSettingsOfEachCommand(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	log := filepath.Join(resolved(t), "log")
	wrapper := resolved(t)
	testutil.WriteScript(
		t,
		filepath.Join(wrapper, "git"),
		"#!/bin/sh\n[ $# -gt 0 ] && echo \"$*\" >>'"+log+"'\nexec '"+r.git.program+"' \"$@\"\n",
	)
	g := newCLI(t, r.temp, "PATH="+wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx := t.Context()
	if _, err := g.Fingerprint(ctx, r.dir, FingerprintOptions{}); err != nil {
		t.Fatal(err)
	}
	fingerprint := strings.Split(strings.TrimSpace(r.readFile(log)), "\n")
	r.write("a", "2")
	if _, err := g.Commit(ctx, r.dir, CommitOptions{Paths: []string{"a"}, Message: "m"}); err != nil {
		t.Fatal(err)
	}
	all := strings.Split(strings.TrimSpace(r.readFile(log)), "\n")

	has := func(line, setting string) bool { return strings.Contains(line, "-c "+setting+" ") }
	commits := 0
	for i, line := range all {
		want := []string{"core.fsmonitor=", "core.untrackedCache=false"}
		if strings.Contains(line, " commit --quiet ") {
			commits++
			want = append(want, "core.logAllRefUpdates=true")
		} else {
			want = append(want, "core.hooksPath="+os.DevNull)
		}
		// The first commands, those of the fingerprint, also read modes and
		// links, but for the two that find the root and HEAD.
		if i < len(fingerprint) && i > 1 && !strings.Contains(line, "rev-parse") {
			want = append(want, "core.fileMode=true", "core.symlinks=true")
		}
		for _, setting := range want {
			if !has(line, setting) {
				t.Errorf("no %s in git %s", setting, line)
			}
		}
	}
	if commits != 1 || len(fingerprint) < 4 {
		t.Errorf("%d commits, %d commands of a fingerprint:\n%s", commits, len(fingerprint), strings.Join(all, "\n"))
	}
}

// A work tree whose checkout is canceled is removed, though the context that
// would remove it is over.
func TestACanceledWorktreeIsRemoved(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, ".gitattributes", "slow filter=slow\n", "slow", "1")
	tree := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))
	ready := filepath.Join(resolved(t), "ready")
	r.run("config", "filter.slow.smudge", "echo $$ >'"+ready+"'; exec sleep 30")
	to := filepath.Join(resolved(t), "linked")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.git.AddWorktree(ctx, r.dir, to, tree, 0) }()
	if _, err := strconv.Atoi(line(t, ready)); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if exists(t, to) || strings.Contains(r.run("worktree", "list"), to) {
		t.Error("the work tree was left")
	}
}

// In a sparse repository the work tree holds the whole tree, and the repository
// stays sparse.
func TestAWorktreeOfASparseRepository(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "in/a", "1", "out/b", "1")
	tree := strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))
	r.run("sparse-checkout", "set", "in")
	to := filepath.Join(resolved(t), "linked")
	if err := r.git.AddWorktree(t.Context(), r.dir, to, tree, 0); err != nil {
		t.Fatal(err)
	}
	if !exists(t, filepath.Join(to, "out", "b")) {
		t.Error("the work tree lacks a file of the tree")
	}
	if got := open(t, to).fingerprint(FingerprintOptions{}); got != tree {
		t.Errorf("the work tree's fingerprint is %s, want %s", got, tree)
	}
	if exists(t, r.path("out/b")) || r.status() != "" {
		t.Errorf("the repository is no longer sparse: %q", r.status())
	}
}

// A file that cannot be reached would keep its old content in the tree.
func TestAFileInAFolderThatCannotBeEntered(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root enters every folder")
	}

	for name, setUp := range map[string]func(r *repo){
		"tracked": func(r *repo) { r.write("d/a", "22") },
		"marked":  func(r *repo) { r.run("update-index", "--skip-worktree", "d/a") },
		"untracked": func(r *repo) {
			r.run("rm", "-q", "--cached", "d/a")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "d/a", "1")
			setUp(r)
			if err := os.Chmod(r.path("d"), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(r.path("d"), 0o700) })
			tree, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{})
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission denied") {
				t.Errorf("%s, %v", tree, err)
			}
		})
	}
}

func TestModesAndLinksUnderConfigurationThatHidesThem(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	if err := os.Symlink("a", r.path("link")); err != nil {
		t.Fatal(err)
	}
	r.run("add", "link")
	r.run("commit", "-q", "-m", "link")
	r.run("config", "core.fileMode", "false")
	r.run("config", "core.symlinks", "false")
	first := r.fingerprint(FingerprintOptions{})
	if err := os.Chmod(r.path("a"), 0o700); err != nil {
		t.Fatal(err)
	}
	changed := r.fingerprint(FingerprintOptions{})
	if changed == first {
		t.Error("a change of mode is not seen")
	}
	r.remove("link")
	r.write("link", "a")
	if r.fingerprint(FingerprintOptions{}) == changed {
		t.Error("a file in place of a link is not seen")
	}
}

func TestASubmoduleThatIsNotCheckedOut(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "GATE-8/7")

	for name, unchecked := range map[string]func(r *repo){
		"an empty folder": func(r *repo) { r.run("submodule", "deinit", "-q", "-f", "sub") },
		"no folder, and marked skip-worktree": func(r *repo) {
			r.run("update-index", "--skip-worktree", "sub")
			r.remove("sub")
		},
		"no folder": func(r *repo) { r.remove("sub") },
		"no folder, and ignored by .gitmodules": func(r *repo) {
			r.run("config", "-f", ".gitmodules", "submodule.sub.ignore", "all")
			r.remove("sub")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := withSubmodule(t)
			checkedOut := r.fingerprint(FingerprintOptions{})
			unchecked(r)
			tree := r.fingerprint(FingerprintOptions{})
			if tree == checkedOut {
				t.Errorf("%s is the tree with the submodule checked out, %s", tree, checkedOut)
			}
			if strings.Contains(r.run("ls-tree", tree), "160000") {
				t.Errorf("the tree %s holds the submodule", tree)
			}
			if again := r.fingerprint(FingerprintOptions{}); again != tree {
				t.Errorf("%s, then %s", tree, again)
			}
		})
	}

	// The tree of the submodule between cannot say it, so the outer one has no
	// fingerprint.
	t.Run("inside another submodule", func(t *testing.T) {
		t.Parallel()
		middle := withSubmodule(t)
		r := newRepo(t, "a", "1")
		r.run("-c", "protocol.file.allow=always", "submodule", "add", "-q", middle.dir, "middle")
		r.run("-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init", "--recursive")
		r.run("commit", "-q", "-m", "add the middle")
		r.fingerprint(FingerprintOptions{})
		r.run("-C", "middle", "submodule", "deinit", "-q", "-f", "sub")
		_, err := r.git.Fingerprint(t.Context(), r.dir, FingerprintOptions{})
		var submodule *SubmoduleError
		if !errors.As(err, &submodule) || !slices.Equal(submodule.Paths, []string{"middle"}) {
			t.Errorf("%v", err)
		}
	})
}

// A folder stands for its files. One that is not committed leaves the index with
// the entries it had, also where a file and a folder took each other's place.
func TestACommitOfFoldersAndOfSwaps(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, c := range map[string]struct {
		change    func(r *repo)
		paths     []string
		committed []string
	}{
		"a new folder": {
			change:    func(r *repo) { r.write("new/x", "1"); r.write("new/y", "1") },
			paths:     []string{"new"},
			committed: []string{"A new/x", "A new/y"},
		},
		"a folder with a new and a changed file": {
			change:    func(r *repo) { r.write("dir/x", "2"); r.write("dir/new", "1") },
			paths:     []string{"dir/"},
			committed: []string{"A dir/new", "M dir/x"},
		},
		"a folder that is gone": {
			change:    func(r *repo) { r.remove("dir") },
			paths:     []string{"dir"},
			committed: []string{"D dir/x"},
		},
		"a file in place of a folder": {
			change:    func(r *repo) { r.remove("dir"); r.write("dir", "1") },
			paths:     []string{"dir", "dir/x"},
			committed: []string{"A dir", "D dir/x"},
		},
		"a folder in place of a file": {
			change:    func(r *repo) { r.remove("a"); r.write("a/y", "1") },
			paths:     []string{"a", "a/y"},
			committed: []string{"A a/y", "D a"},
		},
		"a folder in place of a file, by its own name": {
			change:    func(r *repo) { r.remove("a"); r.write("a/y", "1") },
			paths:     []string{"a"},
			committed: []string{"A a/y", "D a"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "a", "1", "dir/x", "1")
			c.change(r)
			r.hook("pre-commit", "exit 1")
			unchanged := r.refusal()
			if _, err := r.commit(CommitOptions{Paths: c.paths, Message: "m"}); err == nil {
				t.Fatal("no error")
			}
			unchanged()
			r.run("config", "--unset", "core.hooksPath")
			if _, err := r.commit(CommitOptions{Paths: c.paths, Message: "m"}); err != nil {
				t.Fatal(err)
			}
			if got := r.committed(); !slices.Equal(got, c.committed) || r.status() != "" {
				t.Errorf("committed %q, status %q", got, r.status())
			}
		})
	}
}

func readScript(t *testing.T, file string) string {
	t.Helper()
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
