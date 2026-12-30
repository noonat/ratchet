package proc_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

// detached returns a script that starts the inner one in a session of its own,
// outside the child's process group, with its id in the file left, and goes on
// when it has set its traps. The inner script writes no single quote.
func detached(inner string) string {
	return "setsid sh -c '" + inner + "; echo $$ >left; while :; do sleep 0.05; done' >/dev/null 2>&1 & " +
		"while [ ! -s left ]; do sleep 0.01; done; "
}

func TestDescendantsInTheirOwnSessionsStopWhenTheChildExits(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	tests := []struct {
		name      string
		inner     string
		termed    string
		killAfter time.Duration
	}{
		// Run returns as soon as the process has gone, so a long wait costs
		// nothing.
		{
			name:      "on SIGTERM",
			inner:     `trap "echo term >termed; exit" TERM`,
			termed:    "term\n",
			killAfter: 20 * time.Second,
		},
		{
			name:      "on SIGKILL",
			inner:     `trap "" TERM`,
			termed:    "",
			killAfter: 500 * time.Millisecond,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			c := sh(t, detached(tt.inner)+"exit 3")
			c.Mark, c.KillAfterDuration = true, tt.killAfter
			f := wait(t, start(t.Context(), t, c))
			left := pidIn(t, filepath.Join(c.Dir, "left"))
			if f.err != nil || f.result.End != proc.EndExited || f.result.Code != 3 || f.result.Left != nil {
				t.Errorf("result %+v: %v", f.result, f.err)
			}
			if !slices.Contains(f.result.Stopped, left) {
				t.Errorf("stopped %v, without %d", f.result.Stopped, left)
			}
			if running(left) {
				t.Errorf("process %d is still running", left)
			}
			termed, _ := os.ReadFile(filepath.Join(c.Dir, "termed"))
			if string(termed) != tt.termed {
				t.Errorf("the trap wrote %q, want %q", termed, tt.termed)
			}
		})
	}
}

func TestAChildWithoutAMarkLeavesItsSessionsAlone(t *testing.T) {
	t.Parallel()

	c := sh(t, detached(":")+"exit 0")
	f := wait(t, start(t.Context(), t, c))
	left := pidIn(t, filepath.Join(c.Dir, "left"))
	if f.err != nil || !running(left) {
		t.Errorf("process %d was stopped, %+v: %v", left, f.result, f.err)
	}
}

func TestAMarkedDescendantDoesNotHoldTheOutput(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var out bytes.Buffer
	c := sh(t, "setsid sleep 30 & echo $!")
	c.Mark, c.Stdout = true, &out
	f := wait(t, start(t.Context(), t, c))
	left := ours(t, out.String())
	if f.err != nil || running(left) {
		t.Errorf("process %d, %+v: %v", left, f.result, f.err)
	}
}

// The child exits while its descendant is still starting, and in the middle of
// an exec a process shows no environment to find its mark in.
func TestADescendantThatIsStillStartingIsFound(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for range 40 {
		var out bytes.Buffer
		c := sh(t, "setsid sleep 30 >/dev/null 2>&1 & echo $!")
		c.Mark, c.Stdout = true, &out
		if _, err := proc.Run(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if left := ours(t, out.String()); running(left) {
			t.Fatalf("process %d is still running", left)
		}
	}
}

func TestASiblingKeepsItsProcesses(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	sibling := sh(t, detached(":")+"echo >ready; while [ ! -e go ]; do sleep 0.02; done; exit 5")
	sibling.Mark = true
	done := start(t.Context(), t, sibling)
	line(t, filepath.Join(sibling.Dir, "ready"))
	kept := pidIn(t, filepath.Join(sibling.Dir, "left"))

	first := sh(t, detached(":")+"exit 0")
	first.Mark = true
	if f := wait(t, start(t.Context(), t, first)); f.err != nil {
		t.Fatal(f.err)
	}
	if stopped := pidIn(t, filepath.Join(first.Dir, "left")); running(stopped) {
		t.Errorf("the first child's process %d is still running", stopped)
	}
	if !running(kept) {
		t.Errorf("the sibling's process %d was stopped", kept)
	}
	if err := os.WriteFile(filepath.Join(sibling.Dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndExited || f.result.Code != 5 {
		t.Errorf("the sibling's result %+v: %v", f.result, f.err)
	}
	if running(kept) {
		t.Errorf("process %d outlived its own child", kept)
	}
}

// The child does not end until the process in the other session has had a
// SIGTERM, so one that is signaled only after the group has ended is seen.
func TestACancelSignalsEverySessionAtOnce(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := sh(t, detached(`trap "echo term >termed; exit" TERM`)+
		`trap "" TERM; echo >ready; while [ ! -e termed ]; do sleep 0.02; done`)
	c.Mark, c.KillAfterDuration = true, 10*time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	line(t, filepath.Join(c.Dir, "ready"))
	left := pidIn(t, filepath.Join(c.Dir, "left"))
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled || running(left) {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if took := f.after.Sub(canceled); took > 8*time.Second {
		t.Errorf("Run returned %v after the cancel", took)
	}
}

// A second SIGTERM can end a handler that is still cleaning up.
func TestAProcessOfTheGroupGetsOneSIGTERM(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := sh(t, "trap 'echo term >>terms' TERM; echo >ready; while :; do sleep 30 & wait; done")
	c.Mark, c.KillAfterDuration = true, time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	line(t, filepath.Join(c.Dir, "ready"))
	cancel()
	if f := wait(t, done); f.err != nil || f.result.Left != nil {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	terms, err := os.ReadFile(filepath.Join(c.Dir, "terms"))
	if err != nil || strings.Count(string(terms), "term\n") != 1 {
		t.Errorf("the trap ran for %q: %v", terms, err)
	}
}

func TestAHolderOfTheOutputIsNamedAndNotStopped(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	var out bytes.Buffer
	c := sh(t, "setsid sleep 30 & echo $!")
	c.Track, c.Stdout, c.KillAfterDuration = true, &out, 500*time.Millisecond
	f := wait(t, start(t.Context(), t, c))
	left := ours(t, out.String())
	if !errors.Is(f.err, proc.ErrOutputHeld) || !running(left) {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if want := []string{strconv.Itoa(left) + " (sleep)"}; !slices.Equal(f.result.Holders, want) {
		t.Errorf("holders %q, want %q", f.result.Holders, want)
	}
}

// The first thread of a process can exit while others run, and then the process
// shows as a zombie that has no environment.
func TestAProcessWhoseFirstThreadHasExitedIsStillStopped(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/7")

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		script  string
		timeout time.Duration
		want    proc.End
	}{
		"the child, on a cancel": {
			script:  "exec \"$0\" " + exitFirstThread + " left",
			timeout: 0,
			want:    proc.EndCanceled,
		},
		"the child, on a timeout": {
			script:  "exec \"$0\" " + exitFirstThread + " left",
			timeout: 2 * time.Second,
			want:    proc.EndTimedOut,
		},
		"a descendant of the child": {
			script:  "setsid \"$0\" " + exitFirstThread + " left & while [ ! -s left ]; do sleep 0.01; done",
			timeout: 0,
			want:    proc.EndExited,
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			c := sh(t, tt.script)
			c.Args = append(c.Args, binary)
			c.Mark, c.TimeoutDuration, c.KillAfterDuration = true, tt.timeout, time.Second
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			began := time.Now()
			done := start(ctx, t, c)
			pid := pidIn(t, filepath.Join(c.Dir, "left"))
			if proc.HasExited(pid) && tt.want != proc.EndExited {
				t.Error("a child with running threads is taken to have exited")
			}
			if tt.want == proc.EndCanceled {
				cancel()
			}
			f := wait(t, done)
			if f.err != nil || f.result.End != tt.want || f.result.Left != nil {
				t.Errorf("result %+v: %v", f.result, f.err)
			}
			// The process ends by itself only after 20 s.
			if took := f.after.Sub(began); took > 10*time.Second {
				t.Errorf("Run returned after %v", took)
			}
			// Its first thread is a zombie from the start, so the threads are
			// what show whether it has ended.
			if tasks, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task"); err == nil && len(tasks) > 1 {
				t.Errorf("process %d still has %d threads", pid, len(tasks))
			}
		})
	}
}
