package git

import (
	"net/http"
	"net/http/httptest"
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

func TestRootAndHead(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "sub/dir/a", "1")
	for _, dir := range []string{r.dir, r.path("sub/dir")} {
		if root, err := r.git.Root(t.Context(), dir); err != nil || root != r.dir {
			t.Errorf("Root(%s) = %q: %v", dir, root, err)
		}
	}
	head, err := r.git.Head(t.Context(), r.dir)
	want := Head{Commit: r.head(), Tree: strings.TrimSpace(r.run("rev-parse", "HEAD^{tree}"))}
	if err != nil || head != want {
		t.Errorf("Head = %+v, want %+v: %v", head, want, err)
	}
	// A root whose name ends in a newline keeps it.
	odd := open(t, filepath.Join(resolved(t), "ends\n"))
	if err := os.Mkdir(odd.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	odd.run("init", "-q")
	if root, err := odd.git.Root(t.Context(), odd.dir); err != nil || root != odd.dir {
		t.Errorf("Root = %q: %v", root, err)
	}
	if _, err := odd.git.Head(t.Context(), odd.dir); !errors.Is(err, ErrNoCommit) {
		t.Error(err)
	}
}

func TestChangedPaths(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "moved", "the same content\n", "edited", "1", "gone", "1", "kind", "1", "in/a/folder", "1")
	r.run("config", "diff.renames", "true")
	first := r.head()
	r.run("mv", "moved", "sub-moved")
	r.write("edited", "2")
	r.write("in/a/folder", "2")
	r.remove("gone")
	r.remove("kind")
	if err := os.Symlink("edited", r.path("kind")); err != nil {
		t.Fatal(err)
	}
	second := r.fingerprint(FingerprintOptions{})
	got, err := r.git.ChangedPaths(t.Context(), r.dir, first, second)
	want := []Change{
		{
			Path: "edited",
			Kind: KindChanged,
		}, {
			Path: "gone",
			Kind: KindDeleted,
		}, {
			Path: "in/a/folder",
			Kind: KindChanged,
		}, {
			Path: "kind",
			Kind: KindChanged,
		}, {
			Path: "moved",
			Kind: KindDeleted,
		}, {
			Path: "sub-moved",
			Kind: KindAdded,
		},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v: %v", got, want, err)
	}
	if got, err := r.git.ChangedPaths(t.Context(), r.dir, second, second); err != nil || got != nil {
		t.Errorf("a tree against itself: %v: %v", got, err)
	}
}

func TestFileTrackedAndIgnored(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "one\r\n", "sub/b", "1", "kept", "1")
	r.write(".gitignore", "kept\nlogs/\n*.log\n")
	r.write("x.log", "1")
	tree := r.fingerprint(FingerprintOptions{})

	if content, err := r.git.File(t.Context(), r.dir, tree, "a"); err != nil || string(content) != "one\r\n" {
		t.Errorf("File = %q: %v", content, err)
	}
	for _, p := range []string{"absent", "sub", "x.log", "sub/b/c"} {
		if _, err := r.git.File(t.Context(), r.dir, tree, p); !errors.Is(err, ErrNoFile) {
			t.Errorf("File(%q): %v", p, err)
		}
	}
	// A tree that git does not have is a failure, and not a missing file.
	absent := strings.Repeat("1", 40)
	if _, err := r.git.File(t.Context(), r.dir, absent, "a"); err == nil || errors.Is(err, ErrNoFile) {
		t.Errorf("File of an absent tree: %v", err)
	}

	for p, want := range map[string]bool{"a": true, "sub/b": true, "kept": true, "sub": false, "x.log": false, "absent": false} {
		if got, err := r.git.Tracked(t.Context(), r.dir, p); err != nil || got != want {
			t.Errorf("Tracked(%q) = %v: %v", p, got, err)
		}
	}
	// A tracked file is not ignored, and a folder that is absent needs its
	// slash.
	for p, want := range map[string]bool{"x.log": true, "logs/": true, "logs/x": true, "logs": false, "kept": false, "a": false} {
		if got, err := r.git.Ignored(t.Context(), r.dir, p); err != nil || got != want {
			t.Errorf("Ignored(%q) = %v: %v", p, got, err)
		}
	}
	outside := open(t, resolved(t))
	if got, err := outside.git.Ignored(t.Context(), outside.dir, "a"); err == nil || got {
		t.Errorf("Ignored outside git = %v: %v", got, err)
	}
}

func TestWhatGitCouldTakeForAnOptionIsRefused(t *testing.T) {
	t.Parallel()

	g := newCLI(t, resolved(t))
	// The folder is absent, so that anything that starts git fails in another
	// way.
	root := filepath.Join(resolved(t), "absent")
	good := strings.Repeat("a", 40)
	for _, tree := range []string{"", "HEAD", "--output=x", good[:39], good + "a", strings.Repeat("g", 40)} {
		for _, trees := range [][2]string{{tree, good}, {good, tree}} {
			if _, err := g.ChangedPaths(t.Context(), root, trees[0], trees[1]); err == nil || !strings.Contains(err.Error(), "not the id") {
				t.Errorf("ChangedPaths(%q): %v", trees, err)
			}
		}
		if _, err := g.File(t.Context(), root, tree, "a"); err == nil || !strings.Contains(err.Error(), "not the id") {
			t.Errorf("File(%q): %v", tree, err)
		}
		if err := g.AddWorktree(t.Context(), root, root, tree, 0); err == nil || !strings.Contains(err.Error(), "not the id") {
			t.Errorf("AddWorktree(%q): %v", tree, err)
		}
	}
	for _, p := range []string{"", "/a", "..", "../a", "a/..", "./a"} {
		_, ferr := g.File(t.Context(), root, good, p)
		_, terr := g.Tracked(t.Context(), root, p)
		_, ierr := g.Ignored(t.Context(), root, p)
		for _, err := range []error{ferr, terr, ierr} {
			if err == nil || !strings.Contains(err.Error(), "not a path") {
				t.Errorf("%q: %v", p, err)
			}
		}
	}
	for _, p := range []string{"", "relative", "--force"} {
		if err := g.AddWorktree(t.Context(), root, p, good, 0); err == nil || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("AddWorktree at %q: %v", p, err)
		}
		if err := g.RemoveWorktree(t.Context(), root, p); err == nil || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("RemoveWorktree(%q): %v", p, err)
		}
	}
}

func TestNewNeedsGitAndAnAbsoluteFolder(t *testing.T) {
	t.Parallel()

	for _, c := range []Config{
		{
			Env: os.Environ(),
		},
		{
			Env:     os.Environ(),
			TempDir: "tmp",
		},
		{
			Env:     []string{},
			TempDir: resolved(t),
		},
		{
			Env:     []string{"PATH=" + resolved(t)},
			TempDir: resolved(t),
		},
	} {
		if g, err := New(c); err == nil {
			t.Errorf("New with TempDir %q found %s", c.TempDir, g.program)
		}
	}
}

func TestAFailingCommandsErrorHoldsGitsStandardError(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-6/2")

	r := newRepo(t, "a", "1")
	absent := strings.Repeat("1", 40)
	_, err := r.git.ChangedPaths(t.Context(), r.dir, absent, absent)
	var failed *CommandError
	if !errors.As(err, &failed) {
		t.Fatal(err)
	}
	stderr := strings.TrimSpace(failed.Stderr)
	if !strings.Contains(stderr, "fatal:") || !strings.Contains(stderr, absent) || !strings.Contains(err.Error(), stderr) {
		t.Errorf("stderr %q, error %q", stderr, err)
	}
	if failed.Result.End != proc.EndExited || failed.Result.Code == 0 {
		t.Errorf("result %+v", failed.Result)
	}
}

func TestAGitCommandThatWouldAskForAPasswordFails(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/3")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	// Each program that git could ask instead of the terminal records that it
	// ran, and does not answer.
	asked := filepath.Join(resolved(t), "asked")
	askpass := filepath.Join(resolved(t), "askpass")
	testutil.WriteScript(t, askpass, "#!/bin/sh\n[ $# -gt 0 ] || exit 0\necho >>'"+asked+"'\nexec sleep 30\n")
	r := newRepo(t, "a", "1")
	r.run("config", "core.askPass", askpass)

	for _, extra := range [][]string{
		nil,
		{"GIT_ASKPASS=" + askpass},
		{"SSH_ASKPASS=" + askpass},
		{"GIT_TERMINAL_PROMPT=1"},
	} {
		g := newCLI(t, r.temp, extra...)
		g.readTimeout = 10 * time.Second
		for _, commit := range []bool{false, true} {
			_, err := g.run(t.Context(), command{dir: r.dir, commit: commit, args: []string{"ls-remote", server.URL}})
			if err == nil || !strings.Contains(err.Error(), "terminal prompts disabled") {
				t.Errorf("with %q, commit %v: %v", extra, commit, err)
			}
		}
	}
	if exists(t, asked) {
		t.Error("an askpass program ran")
	}
}

func TestEveryCommandHasItsTimeoutAndLocks(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// An alias of a name git does not have shows what a command gets.
	r := newRepo(t, "a", "1")
	r.run("config", "alias.show-it", "!echo $GIT_OPTIONAL_LOCKS $GIT_TERMINAL_PROMPT $LC_ALL")
	for _, c := range []struct {
		command command
		want    string
	}{
		{
			command: command{},
			want:    "0 0 C\n",
		},
		{
			command: command{writes: true},
			want:    "0 C\n",
		},
		{
			command: command{writes: true, commit: true},
			want:    "0\n",
		},
	} {
		c.command.dir, c.command.args = r.dir, []string{"show-it"}
		g := newCLI(t, r.temp, "LC_ALL=", "GIT_OPTIONAL_LOCKS=")
		out, err := g.run(t.Context(), c.command)
		if err != nil || string(out.stdout) != c.want {
			t.Errorf("%+v printed %q, want %q: %v", c.command, out.stdout, c.want, err)
		}
	}

	// A read ends at its own timeout.
	r.run("config", "alias.slow", "!sleep 30")
	r.git.readTimeout = 200 * time.Millisecond
	_, err := r.git.run(t.Context(), command{dir: r.dir, args: []string{"slow"}})
	var failed *CommandError
	if !errors.As(err, &failed) || failed.Result.End != proc.EndTimedOut {
		t.Error(err)
	}
	if got := newCLI(t, r.temp).readTimeout; got != 60*time.Second {
		t.Errorf("a read's timeout is %v", got)
	}
}

// Output that can be incomplete is not an answer.
func TestAReadWhoseOutputIsHeldIsAnError(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	// The process left behind writes its id and then only waits.
	left := filepath.Join(resolved(t), "left")
	r.run("config", "alias.leave", "!sleep 30 & echo $! >'"+left+"'")
	r.git.killAfter = 500 * time.Millisecond
	_, err := r.git.run(t.Context(), command{dir: r.dir, args: []string{"leave"}})
	stopRecorded(t, left)
	if !errors.Is(err, proc.ErrOutputHeld) {
		t.Error(err)
	}
}
