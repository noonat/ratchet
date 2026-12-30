package git

import (
	"strings"
	"testing"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

// indexState is what a refused commit leaves as it was: each entry of the index
// with its mode, id, stage and tag, and its flags, which hold the marks and the
// intent to add. The times that git records for a file are left out, since a
// commit refreshes them.
func (r *repo) indexState() string {
	r.t.Helper()
	state := r.run("--no-optional-locks", "ls-files", "--stage", "-v")
	name := ""
	for line := range strings.Lines(r.run("--no-optional-locks", "ls-files", "--debug")) {
		if !strings.HasPrefix(line, "  ") {
			name = strings.TrimSuffix(line, "\n")
		} else if _, flags, found := strings.Cut(line, "flags: "); found {
			state += name + " " + flags
		}
	}
	return state
}

// refusal records what a commit must leave as it was, and returns the check.
func (r *repo) refusal() func() {
	r.t.Helper()
	index, status, head := r.indexState(), r.status(), r.head()
	return func() {
		r.t.Helper()
		if got := r.indexState(); got != index {
			r.t.Errorf("the index is\n%s\nand was\n%s", got, index)
		}
		if got := r.status(); got != status {
			r.t.Errorf("status went from %q to %q", status, got)
		}
		if r.head() != head {
			r.t.Error("HEAD moved")
		}
	}
}

// git add changes entries that are there, when it is given a folder to add with
// intent, so only the folder's new files are added.
func TestARefusedCommitOfAFolderLeavesEveryEntry(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, setUp := range map[string]func(r *repo){
		"a conflict in the folder": func(r *repo) {
			r.run("checkout", "-q", "-b", "other")
			r.write("dir/x", "other")
			r.run("commit", "-q", "-a", "-m", "other")
			r.run("checkout", "-q", "main")
			r.write("dir/x", "main")
			r.run("commit", "-q", "-a", "-m", "main")
			r.fails("merge", "-q", "other")
			r.write("dir/new", "1")
		},
		"a file added with intent and then removed": func(r *repo) {
			r.write("dir/n", "1")
			r.run("add", "-N", "dir/n")
			r.remove("dir/n")
			r.write("dir/new", "1")
		},
		"a file added with intent": func(r *repo) {
			r.write("dir/n", "1")
			r.run("add", "-N", "dir/n")
			r.write("dir/new", "1")
		},
		"marks, and a file that is staged and edited again": func(r *repo) {
			r.run("update-index", "--assume-unchanged", "dir/x")
			r.run("update-index", "--skip-worktree", "dir/y")
			r.write("dir/z", "2")
			r.run("add", "dir/z")
			r.write("dir/z", "3")
			r.write("dir/new", "1")
		},
		// git add takes the three sides out of the index, and all are put back.
		"a file where a folder holds a conflict": func(r *repo) {
			r.run("checkout", "-q", "-b", "other")
			r.write("dir/x", "other")
			r.run("commit", "-q", "-a", "-m", "other")
			r.run("checkout", "-q", "main")
			r.write("dir/x", "main")
			r.run("commit", "-q", "-a", "-m", "main")
			r.fails("merge", "-q", "other")
			r.remove("dir")
			r.write("dir", "1")
		},
		"a staged removal whose file is left": func(r *repo) {
			r.run("rm", "-q", "--cached", "dir/x")
			r.write("dir/new", "1")
		},
		"marked files where a folder takes a file's place": func(r *repo) {
			r.run("update-index", "--assume-unchanged", "a")
			r.run("update-index", "--skip-worktree", "b")
			r.remove("a")
			r.write("a/new", "1")
			r.remove("b")
			r.write("b/new", "1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRepo(t, "a", "1", "b", "1", "dir/x", "1", "dir/y", "1", "dir/z", "1")
			setUp(r)
			r.hook("pre-commit", "exit 1")
			unchanged := r.refusal()
			if _, err := r.commit(CommitOptions{Paths: []string{"dir", "a", "b"}, Message: "m"}); err == nil {
				t.Fatal("no error")
			}
			unchanged()
		})
	}
}

// git add of a file with a slash after it records the removal of what the index
// held under that name.
func TestASlashAfterAFileAddsNothing(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	r.write("d/x", "1")
	r.run("add", "-N", "d/x")
	r.remove("d")
	r.write("d", "2")
	r.hook("pre-commit", "exit 1")
	unchanged := r.refusal()
	if _, err := r.commit(CommitOptions{Paths: []string{"d/"}, Message: "m"}); err == nil {
		t.Fatal("no error")
	}
	unchanged()
}

// Git can put an intent to add back only with its file there, so a commit that
// would take one's place is not tried.
func TestACommitThatWouldReplaceAnIntentToAdd(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	r.write("n", "1")
	r.run("add", "-N", "n")
	r.remove("n")
	r.write("n/new", "1")
	unchanged := r.refusal()
	_, err := r.commit(CommitOptions{Paths: []string{"n"}, Message: "m"})
	if err == nil || !strings.Contains(err.Error(), `intent to add: "n"`) {
		t.Errorf("%v", err)
	}
	unchanged()
}

// fails runs the test's own git, which is to fail.
func (r *repo) fails(args ...string) {
	r.t.Helper()
	if out, err := gitIn(r.dir, args...); err == nil {
		r.t.Fatalf("git %v did not fail: %s", args, out)
	}
}

// A commit is the call's only when HEAD's history holds it.
func TestAHookThatUndoesACommit(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const wip = "[ -n \"$NESTED\" ] && exit 0\nexport NESTED=1\ngit commit -q -m wip && git reset -q --soft HEAD^\n"
	t.Run("its own, and refuses", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.hook("pre-commit", wip+"exit 1")
		r.write("a", "2")
		unchanged := r.refusal()
		result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
		if err == nil || errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" {
			t.Errorf("%+v, %v", result, err)
		}
		unchanged()
	})
	t.Run("its own, and allows", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.hook("pre-commit", wip+"exit 0")
		r.write("a", "2")
		result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
		if err != nil || result.Commit != r.head() || r.run("log", "-1", "--format=%s") != "m\n" {
			t.Errorf("%+v, HEAD %s: %v", result, r.head(), err)
		}
	})
	t.Run("the call's", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.hook("post-commit", "git reset -q --soft HEAD^")
		r.write("a", "2")
		before := r.head()
		result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
		if !errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" || r.head() != before {
			t.Errorf("%+v, %v", result, err)
		}
	})
}
