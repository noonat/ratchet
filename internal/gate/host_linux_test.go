package gate_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/testutil"
)

// Only Linux can find a process by the mark in its environment (ENG-17).
func TestNothingACommandStartedOutlivesIt(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := t.TempDir()
	// The process leaves the shell's group, where no signal to the group reaches
	// it, and holds none of the output.
	results := run(t, host(), in(
		dir,
		`setsid sh -c 'echo $$ >left; while :; do sleep 0.05; done' >/dev/null 2>&1 & while [ ! -s left ]; do sleep 0.01; done`,
	))
	wantOutcomes(t, results, gate.OutcomePassed)
	gone(t, filepath.Join(dir, "left"))
}

// setsid forks when it leads its process group, and its parent then exits 0
// while the program runs on. A shell replaces itself with the last program of a
// command, so no command's shell may lead the group.
func TestASetsidAtTheEndOfACommandDoesNotPass(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for _, command := range []string{"setsid false", "true && setsid false", "exec setsid false"} {
		results := run(t, host(), in(t.TempDir(), command))
		if r := results[0]; r.Outcome != gate.OutcomeFailed || r.Code != 1 || r.Stopped != nil {
			t.Errorf("%q: %+v", command, r)
		}
	}
	wantOutcomes(t, run(t, host(), in(t.TempDir(), "setsid true")), gate.OutcomePassed)
}

// The command's shell does not lead the group, so a cancel and a timeout have to
// reach past the shell that does.
func TestACancelAndATimeoutReachASetsid(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const command = "setsid sh -c 'echo $$ >pid; exec sleep 100'"
	t.Run("cancel", func(t *testing.T) {
		testutil.Slow(t)
		t.Parallel()
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := start(ctx, gate.Gate{Commands: []gate.Command{in(dir, command)}, Starter: host()})
		testutil.Wait(t, func() (string, bool) {
			content, err := os.ReadFile(filepath.Join(dir, "pid"))
			return "the command has not started", err == nil && strings.HasSuffix(string(content), "\n")
		})
		cancel()
		wantOutcomes(t, returns(t, done), gate.OutcomeCanceled)
		gone(t, filepath.Join(dir, "pid"))
	})
	t.Run("timeout", func(t *testing.T) {
		testutil.Slow(t)
		t.Parallel()
		// The command has to have written its id when the time is up.
		c := in(t.TempDir(), command)
		c.Timeout = 10 * time.Second
		wantOutcomes(t, run(t, host(), c), gate.OutcomeTimedOut)
		gone(t, filepath.Join(c.Folder, "pid"))
	})
}

// A command can ask to leave work behind. It passes, and its result says what
// was stopped.
func TestAPassThatLeftProcessesSaysSo(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, command := range map[string]string{
		"in the background": `sleep 100 >/dev/null 2>&1 & echo $! >pid`,
		"in a session of its own": `setsid --fork sh -c 'echo $$ >pid; exec sleep 100' >/dev/null 2>&1; ` +
			`while [ ! -s pid ]; do sleep 0.01; done`,
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			dir := t.TempDir()
			var narrated []string
			results := gate.Run(t.Context(), gate.Gate{
				Commands: []gate.Command{in(dir, command)}, Starter: host(),
				Output: func(l gate.Line) { narrated = append(narrated, l.Text) },
			})
			wantOutcomes(t, results, gate.OutcomePassed)
			pid := gone(t, filepath.Join(dir, "pid"))
			if !slices.Contains(results[0].Stopped, pid) {
				t.Errorf("stopped %v, without %d", results[0].Stopped, pid)
			}
			if !strings.Contains(strings.Join(narrated, "\n"), "were stopped") {
				t.Errorf("narrated %q", narrated)
			}
		})
	}
}

// gone fails the test when the process whose id the file holds is running, and
// returns the id.
func gone(t *testing.T, file string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(read(t, file)))
	if err != nil {
		t.Fatal(err)
	}
	// One that has been killed can stay a zombie until init waits for it.
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err == nil && !strings.Contains(string(stat), ") Z ") {
		t.Errorf("process %d is still running", pid)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	return pid
}

// What a failed command left running was stopped too, and is said.
func TestAFailureThatLeftProcessesSaysSo(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	dir := t.TempDir()
	results, got := lines(t, host(), in(dir, "sleep 100 >/dev/null 2>&1 & echo $! >pid; exit 1"))
	wantOutcomes(t, results, gate.OutcomeFailed)
	pid := gone(t, filepath.Join(dir, "pid"))
	if !slices.Contains(results[0].Stopped, pid) {
		t.Errorf("stopped %v, without %d", results[0].Stopped, pid)
	}
	said := strings.Join(texts(got, gate.StreamRatchet), "\n")
	if !strings.Contains(said, "left processes running, which were stopped: ") || strings.Contains(said, "passed") {
		t.Errorf("said %q", said)
	}
}
