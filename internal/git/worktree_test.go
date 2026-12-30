package git

import (
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/noonat/ratchet/internal/testutil"
)

// stopRecorded stops the process whose id a script of the test wrote.
func stopRecorded(t *testing.T, file string) {
	t.Helper()
	pid, err := strconv.Atoi(line(t, file))
	if err != nil || pid <= 1 {
		t.Fatalf("not a process id: %v", err)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func TestAScratchWorktree(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1", "gone", "1")
	r.write("a", "2")
	r.remove("gone")
	r.write("sub/new", "3")
	tree := r.fingerprint(FingerprintOptions{})
	ran := filepath.Join(resolved(t), "ran")
	hooks := r.path(".git/hooks")
	testutil.WriteScript(t, filepath.Join(hooks, "post-checkout"), "#!/bin/sh\n[ $# -gt 0 ] && echo >'"+ran+"'\nexit 0\n")
	r.run("config", "core.hooksPath", hooks)
	status, head := r.status(), r.head()

	scratch := open(t, filepath.Join(resolved(t), "scratch tree"))
	if err := r.git.AddWorktree(t.Context(), r.dir, scratch.dir, tree, 0); err != nil {
		t.Fatal(err)
	}
	if scratch.read("a") != "2" || scratch.read("sub/new") != "3" || exists(t, scratch.path("gone")) {
		t.Error("the work tree does not hold the files of the tree")
	}
	if scratch.head() != head {
		t.Error("the work tree is at another commit")
	}
	if exists(t, ran) {
		t.Error("a hook ran")
	}
	// The work tree can be dirty when it is removed.
	scratch.write("a", "dirty")
	scratch.write("more", "1")
	if err := r.git.RemoveWorktree(t.Context(), r.dir, scratch.dir); err != nil {
		t.Fatal(err)
	}
	if exists(t, scratch.dir) || strings.Contains(r.run("worktree", "list"), scratch.dir) {
		t.Error("the work tree is still there")
	}
	if r.status() != status || r.head() != head {
		t.Error("the repository changed")
	}
}

func TestAWorktreeThatCannotBeMade(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	r := newRepo(t, "a", "1")
	// The tree is not there, after the work tree has been made.
	scratch := filepath.Join(resolved(t), "scratch")
	if err := r.git.AddWorktree(t.Context(), r.dir, scratch, strings.Repeat("1", 40), 0); err == nil {
		t.Fatal("no error")
	}
	if exists(t, scratch) || strings.Contains(r.run("worktree", "list"), scratch) {
		t.Error("the work tree was left")
	}
	// A folder that was there before is not removed.
	kept := newRepo(t, "kept", "1")
	tree := r.fingerprint(FingerprintOptions{})
	if err := r.git.AddWorktree(t.Context(), r.dir, kept.dir, tree, 0); err == nil {
		t.Fatal("no error")
	}
	if kept.read("kept") != "1" {
		t.Error("the folder was touched")
	}
	if err := r.git.RemoveWorktree(t.Context(), r.dir, kept.dir); err == nil {
		t.Error("a folder that is no work tree of this repository was removed")
	}
}
