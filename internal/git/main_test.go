package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.Main(m)
}

// repo is a repository of a test's own, with the CLI that works on it.
type repo struct {
	t   testing.TB
	dir string
	// temp is the folder for the CLI's temporary files.
	temp string
	git  *CLI
}

// resolved returns a temporary folder by the path git prints for it.
func resolved(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// newCLI returns a CLI with the test's environment and the extra variables.
func newCLI(t testing.TB, temp string, extra ...string) *CLI {
	t.Helper()
	g, err := New(Config{Env: append(os.Environ(), extra...), TempDir: temp})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// open returns the repository at dir, which may not be one yet.
func open(t testing.TB, dir string) *repo {
	t.Helper()
	temp := resolved(t)
	return &repo{t: t, dir: dir, temp: temp, git: newCLI(t, temp)}
}

// emptyRepo returns a new repository with no commit.
func emptyRepo(t testing.TB) *repo {
	t.Helper()
	r := open(t, filepath.Join(resolved(t), "repo"))
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	r.run("init", "-q")
	return r
}

// newRepo returns a repository with one commit of the files, given as names and
// contents in turn.
func newRepo(t testing.TB, files ...string) *repo {
	t.Helper()
	r := emptyRepo(t)
	for i := 0; i < len(files); i += 2 {
		r.write(files[i], files[i+1])
	}
	r.run("add", "-A")
	r.run("commit", "-q", "--allow-empty", "-m", "first")
	return r
}

func (r *repo) path(name string) string {
	return filepath.Join(r.dir, name)
}

func (r *repo) write(name, content string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(r.path(name)), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.path(name), []byte(content), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) read(name string) string {
	r.t.Helper()
	return r.readFile(r.path(name))
}

// readFile reads a file by its absolute path.
func (r *repo) readFile(path string) string {
	r.t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(content)
}

func (r *repo) remove(name string) {
	r.t.Helper()
	if err := os.RemoveAll(r.path(name)); err != nil {
		r.t.Fatal(err)
	}
}

// run runs the test's own git in the repository.
func (r *repo) run(args ...string) string {
	r.t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = r.dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("git %v in %s: %v\n%s", args, r.dir, err, &stderr)
	}
	return string(out)
}

// gitIn runs the test's own git in the folder, for a command that may fail.
func gitIn(dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// runIn is run with the content of a file as standard input.
func (r *repo) runIn(file string, args ...string) {
	r.t.Helper()
	input, err := os.Open(file)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir, cmd.Stdin = r.dir, input
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// hook installs a script as the named hook. Its first line leaves at once unless
// git runs it for a commit of the CLI, so that the run that WriteScript makes,
// and the test's own commits, do nothing.
func (r *repo) hook(name, script string) {
	r.t.Helper()
	dir := r.path(".git/hooks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	testutil.WriteScript(
		r.t,
		filepath.Join(dir, name),
		"#!/bin/sh\ncase \"$GIT_REFLOG_ACTION\" in *ratchet*) ;; *) exit 0 ;; esac\n"+script+"\n",
	)
	// The test's global configuration turns hooks off.
	r.run("config", "core.hooksPath", dir)
}

func (r *repo) fingerprint(o FingerprintOptions) string {
	r.t.Helper()
	tree, err := r.git.Fingerprint(r.t.Context(), r.dir, o)
	if err != nil {
		r.t.Fatal(err)
	}
	return tree
}

func (r *repo) head() string {
	r.t.Helper()
	return strings.TrimSpace(r.run("rev-parse", "HEAD"))
}

// status reads the status without writing the index.
func (r *repo) status() string {
	r.t.Helper()
	return r.run("--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=all")
}

// line waits for the file to hold a whole line, and returns it.
func line(t testing.TB, file string) string {
	t.Helper()
	var text string
	testutil.Wait(t, func() (string, bool) {
		content, err := os.ReadFile(file)
		var found bool
		text, _, found = strings.Cut(string(content), "\n")
		saw := string(content)
		if err != nil {
			saw = err.Error()
		}
		return saw, found
	})
	return text
}

func exists(t testing.TB, file string) bool {
	t.Helper()
	_, err := os.Lstat(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// emptied waits for the CLI's temporary folder to be empty.
func (r *repo) emptied() {
	r.t.Helper()
	left, err := os.ReadDir(r.temp)
	if err != nil || len(left) > 0 {
		r.t.Errorf("temporary files are left: %v %v", left, err)
	}
}

// old is a time well before any index of a test is written.
var old = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
