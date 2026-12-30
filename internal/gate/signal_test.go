package gate_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/gate"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

// plain runs the command as sh does on its own, leading its process group, and
// returns how it exited and what it wrote.
func plain(t *testing.T, command string) (int, string) {
	t.Helper()
	sh := exec.CommandContext(t.Context(), "sh", "-c", "--", command)
	sh.Dir = t.TempDir()
	sh.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := sh.Output()
	if err != nil && sh.ProcessState == nil {
		t.Fatal(err)
	}
	return sh.ProcessState.ExitCode(), string(out)
}

// A command can signal its own group. The shell that leads the group must not
// end by it, or the command would fail though it passes under sh.
func TestACommandThatSignalsItsGroupPassesAsUnderSh(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	commands := []string{
		"trap '' TERM; kill 0; exit 0",
		"trap 'exit 0' TERM; kill 0; sleep 1; exit 1",
		`sleep 5 & trap "trap '' TERM; kill 0" EXIT; true`,
		"trap",
	}
	for _, signal := range []string{"HUP", "INT", "QUIT", "USR1", "USR2", "PIPE", "ALRM"} {
		commands = append(commands, "trap '' "+signal+"; kill -"+signal+" 0; echo on")
	}
	for _, command := range commands {
		code, out := plain(t, command)
		if code != 0 {
			t.Fatalf("%q exits %d under sh alone", command, code)
		}
		results, lines := lines(t, host(), in(t.TempDir(), command))
		if r := results[0]; r.Outcome != gate.OutcomePassed {
			t.Errorf("%q: %s with %d %v", command, r.Outcome, r.Code, r.End)
		}
		got := strings.Join(texts(lines, gate.StreamOut), "\n")
		if got != strings.TrimSuffix(out, "\n") {
			t.Errorf("%q wrote %q, and under sh alone %q", command, got, out)
		}
	}
}

// A command that ends itself with its group has the code a shell gives.
func TestACommandThatEndsItsGroupFails(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for command, want := range map[string]syscall.Signal{
		"kill 0": syscall.SIGTERM, "kill -HUP 0": syscall.SIGHUP, "kill -INT 0": syscall.SIGINT,
		"kill -USR1 0": syscall.SIGUSR1, "kill -USR2 0": syscall.SIGUSR2,
		"kill -PIPE 0": syscall.SIGPIPE, "kill -ALRM 0": syscall.SIGALRM,
	} {
		r := run(t, host(), in(t.TempDir(), command))[0]
		if r.Outcome != gate.OutcomeFailed || r.End != proc.EndExited || r.Code != 128+int(want) {
			t.Errorf("%q: %s with %d %v", command, r.Outcome, r.Code, r.End)
		}
	}
}

// A signal from outside to the group reaches the command. Only one that the
// leading shell cannot catch is reported as the signal that ended the command.
func TestASignalFromOutsideToTheGroup(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, tt := range map[string]struct {
		signal syscall.Signal
		end    proc.End
		code   int
	}{
		"TERM": {
			signal: syscall.SIGTERM,
			end:    proc.EndExited,
			code:   128 + int(syscall.SIGTERM),
		},
		"KILL": {
			signal: syscall.SIGKILL,
			end:    proc.EndSignaled,
			code:   0,
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			dir := t.TempDir()
			done := start(t.Context(), gate.Gate{
				Commands: []gate.Command{in(dir, "ps -o pgid= -p $$ >group.new; mv group.new group; exec sleep 100")},
				Starter:  host(),
			})
			testutil.Wait(t, func() (string, bool) {
				return "the command has not started", exists(filepath.Join(dir, "group"))
			})
			group, err := strconv.Atoi(strings.TrimSpace(read(t, filepath.Join(dir, "group"))))
			if err != nil || group <= 1 || group == syscall.Getpgrp() {
				t.Fatalf("group %d: %v", group, err)
			}
			if err := syscall.Kill(-group, tt.signal); err != nil {
				t.Fatal(err)
			}
			r := returns(t, done)[0]
			if r.Outcome != gate.OutcomeFailed || r.End != tt.end || r.Code != tt.code {
				t.Errorf("%s with %d %v", r.Outcome, r.Code, r.End)
			}
		})
	}
}

// The leading shell outlasts the SIGTERM of a stop, so a command's own trap has
// its time, and the stop is still reported as what it is.
func TestACommandsOwnTrapHasItsTimeAndAStopIsStillReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	const command = "trap 'sleep 0.3; touch trapped; exit 0' TERM; touch up; sleep 100 & wait"
	t.Run("cancel", func(t *testing.T) {
		testutil.Slow(t)
		t.Parallel()
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := start(ctx, gate.Gate{Commands: []gate.Command{in(dir, command)}, Starter: host()})
		testutil.Wait(t, func() (string, bool) {
			return "the command has not started", exists(filepath.Join(dir, "up"))
		})
		cancel()
		wantOutcomes(t, returns(t, done), gate.OutcomeCanceled)
		if !exists(filepath.Join(dir, "trapped")) {
			t.Error("the trap was cut off")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		testutil.Slow(t)
		t.Parallel()
		c := in(t.TempDir(), command)
		c.Timeout = 10 * time.Second
		wantOutcomes(t, run(t, host(), c), gate.OutcomeTimedOut)
		if !exists(filepath.Join(c.Folder, "trapped")) {
			t.Error("the trap was cut off")
		}
	})
}
