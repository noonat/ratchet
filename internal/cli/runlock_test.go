//go:build linux || darwin

package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/noonat/ratchet/api"
	"github.com/noonat/ratchet/engine"
	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/files"
	"github.com/noonat/ratchet/internal/testutil"
)

func TestRunHolderProcess(t *testing.T) {
	t.Parallel()
	file := os.Getenv("TEST_RATCHET_LOCK_PLAN")
	if file == "" {
		return
	}
	locks := engine.RunLocks{Dir: os.Getenv("TEST_RATCHET_LOCK_DIR")}
	release, err := locks.Acquire(t.Context(), file, os.Getpid(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestCommandsWhenARunHoldsThePlan(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "RUN-2/2")
	testutil.Covers(t, "ORD-4/4")
	testutil.Covers(t, "STA-11/5")
	testutil.Covers(t, "ENG-7/2")
	testutil.Covers(t, "AGC-22/7")
	body := front("1") + "# Plan\n\n" + steps("/", " ")
	root := tree(t, map[string]string{"a.md": body})
	path, alias := filepath.Join(root, "a.md"), filepath.Join(root, "alias.md")
	link(t, path, alias)
	state := root + "/state"
	locks := engine.RunLocks{Dir: state + "/ratchet"}
	run := func(args ...string) ran {
		return session(root, []string{"XDG_STATE_HOME=" + state}, nil, append(args, "--plan", "alias.md")...)
	}
	succeeded(t, run("list"))
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatalf("list created state: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	process := exec.CommandContext(ctx, exe, "-test.run=^TestRunHolderProcess$")
	process.Env = append(os.Environ(), "TEST_RATCHET_LOCK_PLAN="+path, "TEST_RATCHET_LOCK_DIR="+locks.Dir)
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	wait := sync.OnceValue(process.Wait)
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = wait()
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("holder readiness %q: %v", line, err)
	}
	lockPath := filepath.Join(locks.Dir, "runs", fmt.Sprintf("%x.lock", sha256.Sum256([]byte(path))))
	holder := readFile(t, lockPath)
	if !strings.Contains(holder, path) || !strings.Contains(holder, fmt.Sprintf("%d", process.Process.Pid)) {
		t.Fatal(holder)
	}
	other := root + "/other.md"
	put(t, other, plain1("2"))
	otherRelease, err := locks.Acquire(ctx, other, os.Getpid(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := otherRelease(); err != nil {
		t.Fatal(err)
	}

	got := run("list")
	succeeded(t, got)
	if !strings.Contains(got.stdout, "run in progress") {
		t.Fatal(got.stdout)
	}
	step := stepID(t, body, "Step 1")
	detail := run("list", "alias.md")
	succeeded(t, detail)
	if !strings.Contains(detail.stdout, fmt.Sprintf("process %d", process.Process.Pid)) {
		t.Fatal(detail.stdout)
	}
	succeeded(t, run("check"))
	if readFile(t, path) != body {
		t.Fatal("check changed the plan")
	}
	todo := todoID(t, body, "Todo 1")
	refusal := refusalOf(t, run("start", todo, "--out-of-order", "--by", "user", "--json"), api.CodeHeldByRun)
	if !strings.Contains(refusal.Message, fmt.Sprintf("process %d", process.Process.Pid)) || strings.Contains(refusal.Message, "out-of-order") {
		t.Fatalf("%+v", refusal)
	}
	_ = refusalOf(t, run("done", step, "--by", "user", "--json"), api.CodeHeldByRun)
	_ = refusalOf(t, run("done", step, "--json"), api.CodeHeldByRun)
	for _, event := range []string{"ready", "unready", "park", "unpark", "reopen"} {
		target := "alias.md"
		if event == "reopen" {
			target = step
		}
		refusal := refusalOf(t, run("plan", "append", event, target, "-m", "reason", "--json"), api.CodeNotAllowed)
		if len(refusal.Fix) != 0 {
			t.Fatalf("%s: %+v", event, refusal)
		}
	}
	succeeded(t, run("plan", "append", "park", "alias.md", "-m", "reason", "--by", "user"))
	succeeded(t, run("plan", "append", "unpark", "alias.md", "--by", "user"))
	succeeded(t, run("done", todo))
	if release, err := locks.Acquire(ctx, alias, os.Getpid(), time.Now()); err == nil {
		_ = release()
		t.Fatal("a second run acquired the lock")
	} else {
		var refusal *api.Refusal
		if !errors.As(err, &refusal) || refusal.Code != api.CodeRunActive || !strings.Contains(refusal.Message, fmt.Sprint(process.Process.Pid)) {
			t.Fatal(err)
		}
	}
	if err := process.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = wait()
	release, err := locks.Acquire(t.Context(), alias, os.Getpid(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	if holder := readFile(t, lockPath); holder != "" {
		t.Fatalf("release left %q in the lock", holder)
	}
}

// Concurrent writes must share the plan's run lock while the folder lock
// serializes their edits.
func TestConcurrentAppendsShareTheRunLock(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "CON-8/5")
	body := front("1") + "# Plan\n\n" + steps(" ")
	root := tree(t, map[string]string{"a.md": body})
	env := []string{"XDG_STATE_HOME=" + root + "/state"}
	shared, acquired, err := files.RunLock(t.Context(), root+"/state/ratchet", root+"/a.md", false, true)
	if err != nil || !acquired {
		t.Fatalf("hold a shared lock: %v", err)
	}
	defer files.ReleaseRunLock(shared)
	results := make(chan ran, 2)
	for _, event := range []string{"ready", "unready"} {
		go func() { results <- session(root, env, nil, "plan", "append", event, "a.md", "--plan", "a.md") }()
	}
	for range 2 {
		succeeded(t, <-results)
	}
}

func TestMixedDoneFixesRespectEachPlansRunLock(t *testing.T) {
	t.Parallel()
	body := front("1") + "# Held\n\n" + steps("/")
	other := front("2") + "# Free\n\n## Other\n\n- [/] Other work\n"
	root := tree(t, map[string]string{"a.md": body, "b.md": other})
	state := root + "/state"
	locks := engine.RunLocks{Dir: state + "/ratchet"}
	release, err := locks.Acquire(t.Context(), root+"/a.md", os.Getpid(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := release(); err != nil {
			t.Error(err)
		}
	})
	step, todo := stepID(t, body, "Step 1"), todoID(t, body, "Todo 1")
	free := stepID(t, other, "Other")
	for _, tc := range []struct {
		scope []string
		steps []string
		fixes []string
	}{
		{
			scope: []string{"--plan", "a.md"},
			steps: []string{step},
			fixes: []string{"ratchet done " + todo + " --by user --via relay --plan a.md"},
		},
		{
			scope: []string{"--dir", "."},
			steps: []string{step, free},
			fixes: []string{"ratchet done " + todo + " --by user --via relay --dir .", "ratchet done " + free + " --by user --via relay --dir ."},
		},
	} {
		args := append([]string{"done", todo}, tc.steps...)
		args = append(args, tc.scope...)
		args = append(args, "--by", "user", "--via", "relay", "--json")
		got := session(root, []string{"XDG_STATE_HOME=" + state}, nil, args...)
		refusal := refusalOf(t, got, api.CodeStepAlone)
		if !strings.Contains(refusal.Message, "the run closes the step when the attempt ends") || !slices.Equal(refusal.Fix, tc.fixes) {
			t.Fatalf("%+v", refusal)
		}
	}
}

// While a run holds the plan, an agent's ack is refused and a user's ack
// succeeds (RUN-2).
func TestAnAckWhileARunHoldsThePlan(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "RUN-2/2")
	body := front("1") + "# Plan\n\n## Step\n\n```ratchet\nacks: [reviewed]\n```\n\n- [x] Do it\n"
	root := tree(t, map[string]string{"a.md": body})
	path := filepath.Join(root, "a.md")
	step := stepID(t, body, "Step")
	state := root + "/state"
	locks := engine.RunLocks{Dir: state + "/ratchet"}
	run := func(args ...string) ran {
		return session(root, []string{"XDG_STATE_HOME=" + state}, nil, append(args, "--plan", "a.md")...)
	}
	succeeded(t, run("done", step))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	process := exec.CommandContext(ctx, exe, "-test.run=^TestRunHolderProcess$")
	process.Env = append(os.Environ(), "TEST_RATCHET_LOCK_PLAN="+path, "TEST_RATCHET_LOCK_DIR="+locks.Dir)
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	wait := sync.OnceValue(process.Wait)
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = wait()
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("holder readiness %q: %v", line, err)
	}
	_ = refusalOf(t, run("plan", "append", "ack", step, "reviewed", "--json"), api.CodeNotAllowed)
	succeeded(t, run("plan", "append", "ack", step, "reviewed", "--by", "user"))
}
