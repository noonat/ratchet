package git

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

func (r *repo) commit(o CommitOptions) (CommitResult, error) {
	r.t.Helper()
	return r.git.Commit(r.t.Context(), r.dir, o)
}

// committed returns the changes of the last commit, one "status path" for each.
func (r *repo) committed() []string {
	r.t.Helper()
	fields := records([]byte(r.run("show", "--no-renames", "--name-status", "-z", "--format=", "HEAD")))
	var changes []string
	for i := 0; i+1 < len(fields); i += 2 {
		changes = append(changes, fields[i]+" "+fields[i+1])
	}
	slices.Sort(changes)
	return changes
}

func TestACommitHoldsTheNamedPathsAndNothingElse(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "edited", "1", "deleted", "1", "removed", "1", "other", "1", "staged", "1")
	r.run("config", "commit.cleanup", "strip")
	r.write("edited", "2")
	r.write("new/file", "1")
	r.remove("deleted")
	r.run("rm", "-q", "removed")
	r.write("other", "2")
	r.write("unnamed", "1")
	r.write("staged", "2")
	r.run("add", "staged")

	const message = "# A title that starts with a mark\n\n-the body"
	result, err := r.commit(CommitOptions{Paths: []string{"edited", "new/file", "deleted", "removed"}, Message: message})
	if err != nil || result.Warnings != nil || result.Commit != r.head() {
		t.Fatalf("commit %+v: %v", result, err)
	}
	if got, want := r.committed(), []string{"A new/file", "D deleted", "D removed", "M edited"}; !slices.Equal(got, want) {
		t.Errorf("committed %q, want %q", got, want)
	}
	if got := r.run("log", "-1", "--format=%B"); strings.TrimRight(got, "\n") != message {
		t.Errorf("message %q", got)
	}
	// Unnamed changes stay, staged or not.
	if got, want := r.status(), " M other\x00M  staged\x00?? unnamed\x00"; got != want {
		t.Errorf("status %q, want %q", got, want)
	}
}

// Each name could be read as an option, as pathspec magic, as a glob or as two
// names.
var oddNames = []string{"a b", "new\nline", `q"uote'`, "ünïcode-ß", "-dash", "--all", ":colon", ":(top)", "*", "[x]", "back\\slash", "tab\tbed"}

func TestNamesThatGitCouldReadAsSomethingElse(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var files []string
	for _, name := range oddNames {
		files = append(files, name, "1", "dir/"+name, "1")
	}
	r := newRepo(t, files...)
	before := r.fingerprint(FingerprintOptions{})
	for _, name := range oddNames {
		r.write(name, "2 "+name)
		r.write("new "+name, "1")
	}
	after := r.fingerprint(FingerprintOptions{})
	changes, err := r.git.ChangedPaths(t.Context(), r.dir, before, after)
	if err != nil {
		t.Fatal(err)
	}
	want := map[Change]struct{}{}
	for _, name := range oddNames {
		want[Change{Path: name, Kind: KindChanged}] = struct{}{}
		want[Change{Path: "new " + name, Kind: KindAdded}] = struct{}{}
	}
	got := map[Change]struct{}{}
	for _, c := range changes {
		got[c] = struct{}{}
	}
	if len(changes) != len(want) {
		t.Errorf("changes %+v", changes)
	}
	for c := range want {
		if _, found := got[c]; !found {
			t.Errorf("no change %+v", c)
		}
	}

	// Names that are ignored are found to be.
	r.write(".git/info/exclude", ":ig\n:(top)ig\n-ig\n")
	for _, name := range []string{":ig", ":(top)ig", "-ig"} {
		if ignored, err := r.git.Ignored(t.Context(), r.dir, name); err != nil || !ignored {
			t.Errorf("Ignored(%q) = %v: %v", name, ignored, err)
		}
	}

	for _, name := range oddNames {
		for _, p := range []string{name, "dir/" + name} {
			want := "1"
			if p == name {
				want = "2 " + name
			}
			if content, err := r.git.File(t.Context(), r.dir, after, p); err != nil || string(content) != want {
				t.Errorf("File(%q) = %q: %v", p, content, err)
			}
		}
		if tracked, err := r.git.Tracked(t.Context(), r.dir, name); err != nil || !tracked {
			t.Errorf("Tracked(%q) = %v: %v", name, tracked, err)
		}
		for _, p := range []string{name, "other " + name} {
			if ignored, err := r.git.Ignored(t.Context(), r.dir, p); err != nil || ignored {
				t.Errorf("Ignored(%q) = %v: %v", p, ignored, err)
			}
		}
	}

	// One at a time, so that a name read as a pattern takes too much.
	for _, name := range []string{"*", ":(top)", "-dash", "--all", "new\nline", "new :colon"} {
		if _, err := r.commit(CommitOptions{Paths: []string{name}, Message: "one"}); err != nil {
			t.Errorf("committing %q: %v", name, err)
			continue
		}
		status := "M "
		if strings.HasPrefix(name, "new ") {
			status = "A "
		}
		if got := r.committed(); !slices.Equal(got, []string{status + name}) {
			t.Errorf("committing %q committed %q", name, got)
		}
	}
}

func TestACommitThatIsNotMade(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	refused := func(t *testing.T, r *repo, paths ...string) error {
		t.Helper()
		// An entry added for a new file is taken out again.
		unchanged := r.refusal()
		result, err := r.commit(CommitOptions{Paths: paths, Message: "m"})
		if err == nil || result.Commit != "" || errors.Is(err, ErrOutcomeUnknown) {
			t.Fatalf("commit %+v: %v", result, err)
		}
		unchanged()
		return err
	}
	t.Run("a hook refuses it", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.hook("pre-commit", "echo on stdout; echo the hook says no >&2; exit 1")
		r.write("a", "2")
		r.write("new", "1")
		err := refused(t, r, "a", "new")
		var failed *CommandError
		if !errors.As(err, &failed) || !strings.Contains(err.Error(), "the hook says no") || !strings.Contains(err.Error(), "on stdout") {
			t.Error(err)
		}
	})
	t.Run("another process moves HEAD while a hook refuses it", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.hook("pre-commit", "unset GIT_REFLOG_ACTION\n"+
			"git update-ref HEAD \"$(git commit-tree 'HEAD^{tree}' -p HEAD -m other)\"\nexit 1")
		r.write("a", "2")
		index := r.indexState()
		result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
		if got := r.indexState(); got != index {
			t.Errorf("the index is %q, was %q", got, index)
		}
		if err == nil || result.Commit != "" || r.run("log", "-1", "--format=%s") != "other\n" {
			t.Errorf("commit %+v: %v", result, err)
		}
	})
	t.Run("nothing to commit", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		if err := refused(t, r, "a"); !strings.Contains(err.Error(), "nothing to commit") && !strings.Contains(err.Error(), "no changes") {
			t.Errorf("the error lacks git's output: %v", err)
		}
	})
	t.Run("signing fails", func(t *testing.T) {
		t.Parallel()
		// Signing is the user's rule, and is not turned off.
		r := newRepo(t, "a", "1")
		gpg := filepath.Join(resolved(t), "gpg")
		testutil.WriteScript(t, gpg, "#!/bin/sh\necho no secret key >&2\nexit 2\n")
		r.run("config", "commit.gpgSign", "true")
		r.run("config", "gpg.program", gpg)
		r.write("a", "2")
		if err := refused(t, r, "a"); !strings.Contains(err.Error(), "no secret key") {
			t.Error(err)
		}
	})
	t.Run("another git holds the index", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.write("a", "2")
		lock := r.path(".git/index.lock")
		r.write(".git/index.lock", "held")
		err := refused(t, r, "a")
		if r.read(".git/index.lock") != "held" {
			t.Error("the lock was touched")
		}
		if !strings.Contains(err.Error(), lock+" exists, and Ratchet did not remove it") {
			t.Error(err)
		}
	})
	t.Run("a path outside the work tree", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.write("a", "2")
		for _, p := range []string{"", "/etc/passwd", "../x", "a/../..", ".", "a//b", "a\x00b"} {
			if err := refused(t, r, p); !strings.Contains(err.Error(), "not a path") {
				t.Errorf("%q: %v", p, err)
			}
		}
		for _, o := range []CommitOptions{{
			Message: "m",
		}, {
			Paths: []string{"a"},
		}} {
			unchanged := r.refusal()
			if _, err := r.commit(o); err == nil || !strings.Contains(err.Error(), "needs paths and a message") {
				t.Errorf("%+v was not refused", o)
			}
			unchanged()
		}
	})
}

// A commit that was made is never reported as failed, since the caller would
// commit again.
func TestACommitThatWasMadeIsReportedAsMade(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/9")

	made := func(t *testing.T, r *repo, result CommitResult, err error) {
		t.Helper()
		if err != nil || result.Commit != r.head() {
			t.Fatalf("commit %+v, HEAD %s: %v", result, r.head(), err)
		}
	}
	options := CommitOptions{Paths: []string{"a"}, Message: "m"}
	edited := func(t *testing.T, hook, script string) *repo {
		t.Helper()
		r := newRepo(t, "a", "1")
		r.hook(hook, script)
		r.write("a", "2")
		return r
	}
	t.Run("a hook rewrites the message", func(t *testing.T) {
		t.Parallel()
		r := edited(t, "commit-msg", `echo rewritten >"$1"`)
		result, err := r.commit(options)
		made(t, r, result, err)
		if result.Warnings != nil {
			t.Errorf("warnings %q", result.Warnings)
		}
	})
	t.Run("a hook after it amends it", func(t *testing.T) {
		t.Parallel()
		r := edited(t, "post-commit", `[ -n "$AGAIN" ] || AGAIN=1 git commit -q --amend -m amended`)
		result, err := r.commit(options)
		if err != nil || result.Commit != r.head() || r.run("log", "-1", "--format=%s") != "amended\n" {
			t.Errorf("commit %+v: %v", result, err)
		}
	})
	t.Run("a hook after it commits again", func(t *testing.T) {
		t.Parallel()
		r := edited(t, "post-commit", `[ -n "$AGAIN" ] || AGAIN=1 git commit -q --allow-empty -m more`)
		result, err := r.commit(options)
		if err != nil || result.Commit != strings.TrimSpace(r.run("rev-parse", "HEAD^")) {
			t.Errorf("commit %+v: %v", result, err)
		}
	})
	t.Run("the user has the reflog off", func(t *testing.T) {
		t.Parallel()
		r := newRepo(t, "a", "1")
		r.run("config", "core.logAllRefUpdates", "false")
		r.remove(".git/logs")
		r.write("a", "2")
		result, err := r.commit(options)
		made(t, r, result, err)
		// The commit is in the reflog, where it is looked for.
		if !exists(t, r.path(".git/logs/HEAD")) {
			t.Error("no reflog was written")
		}
	})
	t.Run("a hook clears the reflog", func(t *testing.T) {
		t.Parallel()
		r := edited(t, "post-commit", "git reflog expire --expire=now --all")
		result, err := r.commit(options)
		made(t, r, result, err)
	})
	t.Run("canceled after it", func(t *testing.T) {
		t.Parallel()
		ready := filepath.Join(resolved(t), "ready")
		r := edited(t, "post-commit", "echo >'"+ready+"'; exec sleep 30")
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			defer cancel()
			line(t, ready)
		}()
		result, err := r.git.Commit(ctx, r.dir, options)
		made(t, r, result, err)
		if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "was canceled") {
			t.Errorf("warnings %q", result.Warnings)
		}
	})
	t.Run("timed out after it", func(t *testing.T) {
		t.Parallel()
		r := edited(t, "post-commit", "exec sleep 30")
		o := options
		o.Timeout = 2 * time.Second
		result, err := r.commit(o)
		made(t, r, result, err)
		if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "timed out") {
			t.Errorf("warnings %q", result.Warnings)
		}
	})
	t.Run("a hook leaves a process holding the output", func(t *testing.T) {
		t.Parallel()
		left := filepath.Join(resolved(t), "left")
		// Git gives a hook no standard output of its own, so its error stream is
		// what is held.
		r := edited(t, "post-commit", "sleep 30 &\necho $! >'"+left+"'")
		r.git.killAfter = time.Second
		result, err := r.commit(options)
		made(t, r, result, err)
		pid, perr := strconv.Atoi(line(t, left))
		if perr != nil || pid <= 1 {
			t.Fatal(perr)
		}
		defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
		// It is reported and not stopped.
		if syscall.Kill(pid, 0) != nil {
			t.Error("the process was stopped")
		}
		want := "Ratchet cannot name"
		if runtime.GOOS == "linux" {
			want = "still running: " + strconv.Itoa(pid) + " (sleep)"
		}
		if len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], want) {
			t.Errorf("warnings %q, want %q", result.Warnings, want)
		}
	})
}

func TestACommitWhoseOutcomeCannotBeRead(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, script := range map[string]string{
		"git exits 0":       "echo broken >.git/HEAD",
		"git was timed out": "echo broken >.git/HEAD; exec sleep 30",
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			r := newRepo(t, "a", "1")
			r.hook("post-commit", script)
			r.write("a", "2")
			result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m", Timeout: 2 * time.Second})
			if !errors.Is(err, ErrOutcomeUnknown) || result.Commit != "" {
				t.Errorf("commit %+v: %v", result, err)
			}
		})
	}
}

// A new file whose name is a pattern is added alone.
func TestACommitOfANewFileAddsNoOtherToTheIndex(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	r.write("n*", "1")
	r.write("na", "1")
	if _, err := r.commit(CommitOptions{Paths: []string{"n*"}, Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if got := r.status(); got != "?? na\x00" {
		t.Errorf("status %q", got)
	}
}

func TestACanceledCommitLeavesNoLock(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/2")

	r := newRepo(t, "a", "1")
	ready := filepath.Join(resolved(t), "ready")
	r.hook("pre-commit", "echo >'"+ready+"'; exec sleep 30")
	r.write("a", "2")
	r.write("new", "1")
	unchanged := r.refusal()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := r.git.Commit(ctx, r.dir, CommitOptions{Paths: []string{"a", "new"}, Message: "m"})
		done <- err
	}()
	line(t, ready)
	// The test is of nothing unless git holds the lock here.
	if !exists(t, r.path(".git/index.lock")) {
		cancel()
		t.Error(<-done)
		t.Fatal("git holds no lock while its hook runs")
	}
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "index.lock") {
		t.Error(err)
	}
	if exists(t, r.path(".git/index.lock")) {
		t.Error("index.lock is left")
	}
	unchanged()
}

// A git that is killed cannot remove its lock, and Ratchet cannot tell that the
// lock is that git's.
func TestALockThatIsLeftIsNamedAndKept(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	// The hook's parent is git. The case keeps a fault from killing anything
	// else.
	r.hook("pre-commit", `case "$(ps -o comm= -p $PPID)" in git|*/git) kill -9 $PPID ;; esac`)
	r.write("a", "2")
	index := r.indexState()
	result, err := r.commit(CommitOptions{Paths: []string{"a"}, Message: "m"})
	if got := r.indexState(); got != index {
		t.Errorf("the index is %q, was %q", got, index)
	}
	lock := r.path(".git/index.lock")
	if err == nil || result.Commit != "" || !strings.Contains(err.Error(), lock+" exists, and Ratchet did not remove it") {
		t.Errorf("commit %+v: %v", result, err)
	}
	if !exists(t, lock) {
		t.Error("the lock was removed")
	}
	_ = os.Remove(lock)
}

// The folder of a submodule is its entry in the index.
func TestACommitOfASubmodule(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := withSubmodule(t)
	r.write("sub/inner", "2")
	r.run("-C", "sub", "commit", "-q", "-a", "-m", "two")
	if _, err := r.commit(CommitOptions{Paths: []string{"sub"}, Message: "m"}); err != nil {
		t.Fatal(err)
	}
	if got := r.committed(); !slices.Equal(got, []string{"M sub"}) {
		t.Errorf("committed %q", got)
	}
}
