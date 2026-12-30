package engine_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/git"
	"github.com/noonat/ratchet/internal/testutil"
	"github.com/noonat/ratchet/plan"
)

// gitFixture is a repository with one commit, which ignores its build folder.
var gitFixture = testutil.NewTemplate(func(t testing.TB, dir string) {
	for name, content := range map[string]string{".gitignore": "build/\n", "main": "1", "docs/index": "1"} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-q", "-m", "first"}} {
		cmd := exec.CommandContext(context.Background(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
})

// newGitCheckout returns a checkout of one repository on real git, whose git
// processes are logged, and the function that returns their number since the
// last call of it.
func newGitCheckout(t *testing.T) (*checkout, func() int) {
	t.Helper()
	c := &checkout{t: t}
	c.files("plan.md")
	repo := gitFixture.Copy(t)
	c.write("ratchet.json", `{"version": 1, "workspace": {"repos": {"app": "`+repo+`", "web": "`+repo+`"}}}`)
	c.open()

	program, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	log := c.path("git.log")
	if err := os.Mkdir(c.path("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	testutil.WriteScript(t, c.path("bin/git"), "#!/bin/sh\necho \"$1\" >>'"+log+"'\nexec '"+program+"' \"$@\"\n")
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "PATH=") {
			env = append(env, v)
		}
	}
	env = append(env, "PATH="+c.path("bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	cli, err := git.New(git.Config{Env: env, TempDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	c.engine = engine.Engine{Git: func() (git.Git, error) { return cli, nil }}

	count := func() int {
		t.Helper()
		content, err := os.ReadFile(log)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if err := os.RemoveAll(log); err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(content), "\n")
	}
	// The script's first run, which WriteScript makes, is not the gate's.
	count()
	return c, count
}

// repository returns the folder that app is mapped to.
func (c *checkout) repository() string { return c.workspace.Mappings[0].Dir }

// oneRepository is the request for the second step, whose gate runs in app.
func oneRepository(c *checkout, commands ...string) engine.GateRequest {
	c.t.Helper()
	gates := "repos: [app]\ngates:\n"
	for _, command := range commands {
		gates += "  - " + command + "\n"
	}
	c.content = "---\nratchet: 1\nplan: p-22222222\n" + gates + "---\n\n# A\n\n## Step\n\n- [x] Do\n"
	return c.request(0)
}

// The fingerprints of a gate are taken once before its commands and once after,
// whatever their number (ENG-13).
func TestTheGitProcessesOfAGate(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// The numbers of one fingerprint and of two, measured with git 2.56.1. The
	// plan is outside the repository. One inside it adds an update-index to
	// each fingerprint that finds it in the index.
	const reused, run = 7, 14
	for _, commands := range [][]string{{"make check"}, {"make check", "make lint", "make docs"}} {
		c, count := newGitCheckout(t)
		first := c.send(t.Context(), oneRepository(c, commands...))
		if got := count(); !first.Passed || got != run {
			t.Errorf("%d commands: passed %t with %d git processes, want %d", len(commands), first.Passed, got, run)
		}
		again := c.send(t.Context(), oneRepository(c, commands...))
		if got := count(); !again.Passed || len(c.ran) > 0 || got != reused {
			t.Errorf("%d commands reused: ran %q with %d git processes, want %d", len(commands), c.ran, got, reused)
		}
	}
}

// A close of a step with one repository starts no git process beyond those of
// its gate.
func TestTheGitProcessesOfAClose(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-13/4")

	c, count := newGitCheckout(t)
	oneRepository(c, "make check")
	c.content = strings.Replace(c.content, "- [x] Do", "- [/] Do", 1)
	c.write("plan.md", c.content)
	c.engine = engine.WithStarter(c.engine, c)
	// The numbers of TestTheGitProcessesOfAGate.
	const reused, run = 7, 14
	c.wantClosed(c.done(0), "closed")
	if got := count(); got != run {
		t.Errorf("a close started %d git processes, want at most %d", got, run)
	}
	reopen := engine.Append{
		Event: plan.EventReopen, Target: c.id(0), Reason: "again", Caller: engine.Caller{By: plan.RoleUser},
	}
	if _, err := c.engine.Append(t.Context(), c.scope(), reopen); err != nil {
		t.Fatal(err)
	}
	c.wantClosed(c.done(0), "closed")
	if got := count(); got != reused || len(c.ran) != 0 {
		t.Errorf("a close that reused started %d git processes and ran %q, want %d", got, c.ran, reused)
	}
}

// A build that writes only ignored files leaves the fingerprint as it was, and
// an edit ends the reuse, on real git.
func TestReuseOnRealGit(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c, _ := newGitCheckout(t)
	repo := c.repository()
	build := func(string) {
		if err := os.MkdirAll(filepath.Join(repo, "build"), 0o755); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(repo, "build/out"), []byte("1"), 0o644); err != nil {
			t.Error(err)
		}
	}
	c.during = build
	c.wantRan(c.send(t.Context(), oneRepository(c, "make check")), true, "make check")
	c.during = nil
	c.wantRan(c.send(t.Context(), oneRepository(c, "make check")), true)

	if err := os.WriteFile(filepath.Join(repo, "docs/index"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	c.wantRan(c.send(t.Context(), oneRepository(c, "make check")), true, "make check")
}

var _ gate.Starter = (*checkout)(nil)
