//go:build linux || darwin

package proc

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/testutil"
)

// noProcess is above the highest id a process can have, so that a fault which
// signaled it for real would reach nothing.
const noProcess = 1 << 30

// fake stands for one marked process. The scan finds it from the scan numbered
// from, and until it has had the signal that ends it. The first refusals of
// SIGTERM do not reach it, as with a process in the middle of an exec.
type fake struct {
	from     int
	refusals int
	endedBy  syscall.Signal
	delay    time.Duration

	scans int
	ended bool
	calls []syscall.Signal
}

func (f *fake) finder() finder {
	return finder{
		marked: func(string) ([]int, error) {
			f.scans++
			time.Sleep(f.delay)
			if f.ended || f.scans < f.from {
				return nil, nil
			}
			return []int{noProcess}, nil
		},
		signal: func(_ int, _ string, sig syscall.Signal) (bool, error) {
			f.calls = append(f.calls, sig)
			if sig == syscall.SIGTERM && f.refusals > 0 {
				f.refusals--
				return false, nil
			}
			f.ended = f.ended || sig == f.endedBy
			return true, nil
		},
	}
}

func TestStoppingMarkedProcesses(t *testing.T) {
	t.Parallel()

	const term, kill = syscall.SIGTERM, syscall.SIGKILL
	tests := []struct {
		name      string
		fake      fake
		killAfter time.Duration
		want      []syscall.Signal
	}{
		{
			// A process in the middle of an exec shows no environment, so the
			// first scan can miss it.
			name:      "one that the first scan missed",
			fake:      fake{from: 2, endedBy: term},
			killAfter: time.Minute,
			want:      []syscall.Signal{term},
		},
		{
			name:      "one that the SIGTERM did not reach is tried again",
			fake:      fake{refusals: 1, endedBy: term},
			killAfter: time.Minute,
			want:      []syscall.Signal{term, term},
		},
		{
			name:      "one that does not end has one SIGTERM and then SIGKILL",
			fake:      fake{endedBy: kill},
			killAfter: 100 * time.Millisecond,
			want:      []syscall.Signal{term, kill},
		},
		{
			// The wait counts from the SIGTERM, not from before a slow scan.
			name:      "a scan that takes longer than the wait",
			fake:      fake{endedBy: kill, delay: 50 * time.Millisecond},
			killAfter: 10 * time.Millisecond,
			want:      []syscall.Signal{term, kill},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.fake
			left, err := f.finder().stop(0, "A=1", tt.killAfter)
			if err != nil || left != nil || !slices.Equal(f.calls, tt.want) {
				t.Errorf("sent %v, want %v, left %v: %v", f.calls, tt.want, left, err)
			}
		})
	}
}

// Nothing but the wait is between SIGTERM and SIGKILL, however long a scan
// takes: the first scan that ends after it is the one SIGKILL goes with.
func TestSIGKILLGoesWithTheFirstScanAfterTheWait(t *testing.T) {
	t.Parallel()

	const killAfter = 100 * time.Millisecond
	f := fake{endedBy: syscall.SIGKILL}
	found := f.finder()
	scan := found.marked
	found.marked = func(mark string) ([]int, error) {
		if f.scans == 1 {
			time.Sleep(killAfter)
		}
		return scan(mark)
	}
	signal, at := found.signal, 0
	found.signal = func(pid int, mark string, sig syscall.Signal) (bool, error) {
		if sig == syscall.SIGKILL && at == 0 {
			at = f.scans
		}
		return signal(pid, mark, sig)
	}
	left, err := found.stop(0, "A=1", killAfter)
	if err != nil || left != nil || at != 2 {
		t.Errorf("SIGKILL with scan %d, left %v: %v", at, left, err)
	}
}

func TestAProcessThatOutlivesSIGKILLIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// No signal ends it, as for one that is stuck in the kernel.
	f := fake{}
	left, err := f.finder().stop(0, "A=1", 10*time.Millisecond)
	if err != nil || !slices.Equal(left, []int{noProcess}) {
		t.Errorf("left %v: %v", left, err)
	}
}

// stuck is a finder that always finds one process that no signal ends.
var stuck = fake{}

// marking returns a command that runs the script with a mark.
func marking(t *testing.T, script string) Cmd {
	t.Helper()
	return Cmd{
		Path: "/bin/sh", Args: []string{"-c", script}, Dir: t.TempDir(),
		Env: []string{"PATH=/usr/bin:/bin"}, Mark: true, KillAfterDuration: 100 * time.Millisecond,
	}
}

func TestWhatTheStopFindsIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	broken := errors.New("the scan failed")
	failing := finder{
		marked: func(string) ([]int, error) { return nil, broken },
		signal: func(int, string, syscall.Signal) (bool, error) { return false, nil },
	}
	tests := []struct {
		name    string
		script  string
		timeout time.Duration
		want    End
	}{
		{
			name:    "after an exit",
			script:  "exit 0",
			timeout: 0,
			want:    EndExited,
		},
		{
			name:    "after a timeout",
			script:  "sleep 30",
			timeout: 100 * time.Millisecond,
			want:    EndTimedOut,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			c := marking(t, tt.script)
			c.TimeoutDuration = tt.timeout

			f := stuck
			result, err := runWith(t.Context(), c, f.finder())
			if err != nil || result.End != tt.want || !slices.Equal(result.Left, []int{noProcess}) {
				t.Errorf("result %+v: %v", result, err)
			}

			if result, err = runWith(t.Context(), c, failing); !errors.Is(err, broken) || result.End != tt.want {
				t.Errorf("result %+v: %v", result, err)
			}
		})
	}
}

// holding returns a command whose child leaves a process in another session
// that holds its output, with the process's id in the file left.
func holding(t *testing.T, then string) Cmd {
	t.Helper()
	// The script takes no mark, so that only a test's finder can find anything.
	// The test binary leaves the group for a session of its own, and runs
	// sleep, as TestMain has it. The script goes on once it has.
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	c := marking(t, "\"$0\" new-session left sleep 30 & while [ ! -s left ]; do sleep 0.01; done; echo $$ >pid; "+then)
	c.Args = append(c.Args, binary)
	c.Stdout, c.Mark = io.Discard, false
	t.Cleanup(func() {
		content, _ := os.ReadFile(filepath.Join(c.Dir, "left"))
		if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil && pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return c
}

func TestOutputThatIsStillHeldAfterAStopIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := holding(t, "sleep 30")
	c.TimeoutDuration = 200 * time.Millisecond
	result, err := Run(t.Context(), c)
	if !errors.Is(err, ErrOutputHeld) || result.End != EndTimedOut {
		t.Errorf("result %+v: %v", result, err)
	}
}

// A cancel while output is still being read stops what is within reach, and
// says what that did not end.
func TestACancelWhileOutputIsStillBeingRead(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := holding(t, "exit 7")
	c.KillAfterDuration = time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scans := 0
	f := finder{
		// The sweep after the exit finds nothing. The next is the stop for the
		// cancel.
		marked: func(string) ([]int, error) {
			// The child is waited for only after the last signal to its group, so
			// its id is still its own.
			content, _ := os.ReadFile(filepath.Join(c.Dir, "pid"))
			pid, err := strconv.Atoi(strings.TrimSpace(string(content)))
			if err != nil || syscall.Kill(pid, 0) != nil {
				t.Errorf("the child %d has been waited for during a scan: %v", pid, err)
			}
			// macOS says that a child has exited a moment before it lists it as
			// a zombie.
			testutil.Wait(t, func() (string, bool) {
				return "the child has not exited", hasExited(pid)
			})
			scans++
			switch {
			case scans == 2:
				cancel()
				return nil, nil
			case scans > 2 && ctx.Err() != nil:
				return []int{noProcess}, nil
			}
			return nil, nil
		},
		signal: func(int, string, syscall.Signal) (bool, error) { return true, nil },
	}
	c.Mark = true
	result, err := runWith(ctx, c, f)
	if !errors.Is(err, ErrOutputHeld) || result.End != EndExited || result.Code != 7 || !slices.Equal(result.Left, []int{noProcess}) {
		t.Errorf("result %+v: %v", result, err)
	}
}

// A stop that fails after a cancel that came while the output was being read is
// part of the error.
func TestAStopThatFailsWhileTheOutputIsReadIsReported(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// The holder is in another session, so the output stays open after the child.
	c := holding(t, "")
	c.KillAfterDuration = 30 * time.Second
	broken := errors.New("the scan failed")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runWith(ctx, c, finder{
			marked: func(string) ([]int, error) { return nil, broken },
			signal: signalMarked,
		})
		done <- err
	}()
	pid := written(t, filepath.Join(c.Dir, "pid"))
	testutil.Wait(t, func() (string, bool) { return "the child is running", hasExited(pid) })
	cancel()
	if err := <-done; !errors.Is(err, broken) {
		t.Errorf("error %v", err)
	}
}

// slowly takes a while over each write.
type slowly struct{}

func (slowly) Write(p []byte) (int, error) {
	time.Sleep(20 * time.Millisecond)
	return len(p), nil
}

// A process that writes without end and a caller that takes its time would
// otherwise hold a canceled Run for as long as 16 MiB of writes take.
func TestAStopEndsThoughOutputKeepsComing(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	// yes ends when proc closes the pipe.
	c := holding(t, "sleep 30")
	c.Args[1] = strings.Replace(c.Args[1], "new-session left sleep 30", "new-session left yes", 1)
	c.Stdout, c.KillAfterDuration = slowly{}, time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := Run(ctx, c)
		done <- err
	}()
	written(t, filepath.Join(c.Dir, "pid"))
	canceled := time.Now()
	cancel()
	err := <-done
	// The error below says that the stop's limit ended the reading. This bound
	// is only under the 10 seconds that the other end, 16 MiB read, takes.
	if took, limit := time.Since(canceled), c.KillAfterDuration+killWaitDuration+5*time.Second; took > limit {
		t.Errorf("Run returned %v after the cancel, more than %v", took, limit)
	}
	// The time ran out in Write, so the pipe is not said to be held.
	if !errors.Is(err, ErrOutputCut) || errors.Is(err, ErrOutputHeld) {
		t.Errorf("error %v", err)
	}
}

// A Write that outlasts a stop's limit leaves the reading cut, which says
// nothing about who holds the pipe.
func TestAReadThatBeginsAfterTheCutoffIsCutNotHeld(t *testing.T) {
	t.Parallel()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})
	if _, err := w.WriteString("a"); err != nil {
		t.Fatal(err)
	}
	o := &output{from: r}
	// The stop begins, and its time runs out, while the first Write is called.
	ending, err := o.drain(writerFunc(func(p []byte) (int, error) {
		o.limit(time.Minute)
		(&streams{outputs: []*output{o}}).cutAt(time.Now())
		return len(p), nil
	}))
	if ending != outputEndCut || err != nil {
		t.Errorf("ending %d: %v", ending, err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// written waits for the file to hold a process id on a line, and returns it.
func written(t *testing.T, file string) int {
	t.Helper()
	pid := 0
	testutil.Wait(t, func() (string, bool) {
		content, err := os.ReadFile(file)
		text, _, whole := strings.Cut(string(content), "\n")
		if err != nil || !whole {
			return "no line", false
		}
		pid, err = strconv.Atoi(text)
		return text, err == nil
	})
	return pid
}
