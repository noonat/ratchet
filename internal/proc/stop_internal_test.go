//go:build linux || darwin

package proc

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/testutil"
)

// The recorder signals nothing, so a fault in the refusal cannot reach the
// user's processes.
func TestAGroupThatIsNotAChildsIsNeverSignaled(t *testing.T) {
	t.Parallel()

	var sent []int
	kill := func(pid int, _ syscall.Signal) error {
		sent = append(sent, pid)
		return nil
	}
	for _, pgid := range []int{0, 1, -1, -100} {
		if err := signalGroup(kill, pgid, syscall.SIGTERM); err == nil {
			t.Errorf("group %d was not refused", pgid)
		}
	}
	if err := signalGroup(kill, 100, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, []int{-100}) {
		t.Errorf("signaled %v", sent)
	}
}

// These send signal 0, which signals nothing, so that a fault in the refusal is
// harmless.
func TestAProcessThatIsNotADescendantIsRefused(t *testing.T) {
	t.Parallel()

	for _, pid := range []int{0, 1, -1, os.Getpid()} {
		if _, err := signalMarked(pid, "A=1", 0); err == nil {
			t.Errorf("process %d was not refused", pid)
		}
	}
	if _, err := signalMarked(os.Getppid(), "", 0); err == nil {
		t.Error("an empty mark was not refused")
	}
}

func TestTheDefaultWaitAndASetOne(t *testing.T) {
	t.Parallel()

	if got := (Cmd{}).killAfterDuration(); got != 5*time.Second {
		t.Errorf("the default wait is %v", got)
	}
	if got := (Cmd{KillAfterDuration: time.Millisecond}).killAfterDuration(); got != time.Millisecond {
		t.Errorf("a set wait is %v", got)
	}
}

func TestACanceledCommandThatIgnoresSIGTERMIsGone(t *testing.T) {
	t.Parallel()
	testutil.Covers(t, "ENG-17/1")

	// Unset, the wait before SIGKILL is 5 seconds. Here it is short, and the
	// command is gone before the unset wait would have run out, which shows that
	// the set one is used. The second that the bound of 6 seconds leaves for the
	// stop itself depends on the machine's load, and is not measured here:
	// TestSIGKILLGoesWithTheFirstScanAfterTheWait has the order.
	if got := (Cmd{}).killAfterDuration(); got != 5*time.Second {
		t.Fatalf("the default wait is %v", got)
	}
	const short = 200 * time.Millisecond
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	over := make(chan Result, 1)
	go func() {
		result, err := Run(ctx, Cmd{
			Path: "/bin/sh", Args: []string{"-c", "trap '' TERM; echo >ready; exec sleep 30"},
			Dir: dir, Env: []string{"PATH=/usr/bin:/bin"}, KillAfterDuration: short,
		})
		if err != nil {
			t.Error(err)
		}
		over <- result
	}()
	testutil.Wait(t, func() (string, bool) {
		content, _ := os.ReadFile(filepath.Join(dir, "ready"))
		return "no ready file", len(content) > 0
	})
	canceled := time.Now()
	cancel()
	result := <-over
	took := time.Since(canceled)
	if result.End != EndCanceled || result.Left != nil {
		t.Errorf("result %+v", result)
	}
	if took < short || took >= defaultKillAfterDuration {
		t.Errorf("the command was gone %v after the cancel", took)
	}
}

// A process is signaled only while it has the mark, so that one that was given a
// found process's id is left alone.
func TestSignalMarkedChecksTheMarkAgain(t *testing.T) {
	t.Parallel()

	const mark = "_RATCHET_CHILD_test=1"
	for _, tt := range []struct {
		name  string
		given []string
		want  syscall.Signal
	}{
		{
			name:  "with the mark",
			given: []string{mark},
			want:  syscall.SIGKILL,
		},
		{
			name:  "without it",
			given: []string{},
			want:  syscall.SIGTERM,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := os.Stat("/proc/self/environ"); err != nil {
				t.Skip("marks are read from /proc")
			}
			cmd := exec.CommandContext(t.Context(), "/bin/sleep", "30")
			cmd.Env = tt.given
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			// Start returns while the program can still be in the middle of its
			// exec, when it shows no environment.
			testutil.Wait(t, func() (string, bool) {
				content, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/cmdline")
				environment, _ := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/environ")
				ready := err == nil && len(content) > 0 && (len(tt.given) == 0 || len(environment) > 0)
				return string(content), ready
			})
			sent, err := signalMarked(cmd.Process.Pid, mark, syscall.SIGKILL)
			if err != nil || sent != (tt.want == syscall.SIGKILL) {
				t.Errorf("sent %v: %v", sent, err)
			}
			// A process that has the SIGKILL already dies of it, and not of
			// this.
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
			status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
			if !ok || status.Signal() != tt.want {
				t.Errorf("the process ended with %v, want %v", cmd.ProcessState, tt.want)
			}
		})
	}
}

func TestAGroupOfZombiesHasEnded(t *testing.T) {
	t.Parallel()

	cmd := exec.CommandContext(t.Context(), "/bin/sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	pid := cmd.Process.Pid
	members := group{pgid: pid}
	if hasExited(pid) {
		t.Error("a running child has exited")
	}
	if live, err := members.live(); err != nil || !live {
		t.Errorf("a running group is live %v: %v", live, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := awaitExit(pid); err != nil {
		t.Fatal(err)
	}
	// It is not waited for, so it stays a zombie, and the member found above is
	// that zombie now. macOS says that a child has exited a moment before it
	// lists it as a zombie.
	testutil.Wait(t, func() (string, bool) {
		live, err := members.live()
		if err != nil {
			return err.Error(), false
		}
		return "a group of one zombie is live", !live
	})
	if !hasExited(pid) {
		t.Error("a zombie has not exited")
	}
	_ = cmd.Wait()
	if !hasExited(pid) {
		t.Error("a child that was waited for has not exited")
	}
}
