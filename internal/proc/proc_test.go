//go:build linux || darwin

package proc_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/noonat/ratchet/internal/errors"
	"github.com/noonat/ratchet/internal/proc"
	"github.com/noonat/ratchet/internal/testutil"
)

const path = "PATH=/usr/bin:/bin"

// sh returns a command that runs the script in a folder of its own.
func sh(t *testing.T, script string) proc.Cmd {
	t.Helper()
	dir := t.TempDir()
	// A script that leaves a process puts its id in the file left. It is stopped
	// however the test ends, once Run has returned.
	t.Cleanup(func() {
		content, _ := os.ReadFile(filepath.Join(dir, "left"))
		if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil && pid > 1 && running(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return proc.Cmd{Path: "/bin/sh", Args: []string{"-c", script}, Dir: dir, Env: []string{path}}
}

type finished struct {
	result proc.Result
	err    error
	after  time.Time
}

// start runs the command in a goroutine, which the test waits for before it
// returns.
func start(ctx context.Context, t *testing.T, c proc.Cmd) <-chan finished {
	t.Helper()
	done := make(chan finished, 1)
	over := make(chan struct{})
	go func() {
		defer close(over)
		result, err := proc.Run(ctx, c)
		done <- finished{result: result, err: err, after: time.Now()}
	}()
	t.Cleanup(func() { <-over })
	return done
}

func wait(t *testing.T, done <-chan finished) finished {
	t.Helper()
	select {
	case f := <-done:
		return f
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return")
		return finished{}
	}
}

// line waits for the file to hold a whole line, and returns it.
func line(t *testing.T, file string) string {
	t.Helper()
	var text string
	testutil.Wait(t, func() (string, bool) {
		content, err := os.ReadFile(file)
		var found bool
		text, _, found = strings.Cut(string(content), "\n")
		saw := "content " + strconv.Quote(string(content))
		if err != nil {
			saw = err.Error()
		}
		return saw, found
	})
	return text
}

// pidIn returns the process id in the file, which a script of the test wrote,
// and stops that process when the test ends if it is still running.
func pidIn(t *testing.T, file string) int {
	t.Helper()
	return ours(t, line(t, file))
}

func ours(t *testing.T, text string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || pid <= 1 {
		t.Fatalf("not a process id: %q", text)
	}
	t.Cleanup(func() {
		if running(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	return pid
}

// running reports whether the process has not exited. A zombie has.
func running(pid int) bool {
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		// The process has gone since the signal, or there is no /proc, as on
		// macOS, where proc.HasExited asks the kernel about any process.
		_, noProc := os.Stat("/proc/self/stat")
		return noProc != nil && !proc.HasExited(pid)
	}
	return !strings.Contains(string(stat[bytes.LastIndexByte(stat, ')')+1:]), " Z ")
}

func TestAChildGetsOnlyWhatItIsGiven(t *testing.T) {
	t.Parallel()

	inherited := []string{path, "A=1", "GIT_DIR=/x", "GIT_INDEX_FILE=/y", "GIT_WORK_TREE=/z", "GIT_CONFIG_GLOBAL=g"}
	program, err := proc.LookPath("env", inherited)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		given []string
		set   []string
		got   []string
	}{
		{
			name:  "removes git's repository variables, then adds its own",
			given: inherited,
			set:   []string{"GIT_INDEX_FILE=/mine", "B=2"},
			got:   []string{"A=1", "B=2", "GIT_CONFIG_GLOBAL=g", "GIT_INDEX_FILE=/mine", path},
		},
		{
			name:  "an empty environment stays empty",
			given: []string{},
		},
		{
			name:  "nothing left after removal",
			given: []string{"GIT_DIR=/x"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			before := slices.Clone(tt.given)
			_, err := proc.Run(t.Context(), proc.Cmd{Path: program, Dir: t.TempDir(), Env: tt.given, Set: tt.set, Stdout: &out})
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Fields(out.String())
			slices.Sort(got)
			if !slices.Equal(got, tt.got) {
				t.Errorf("the child got %q, want %q", got, tt.got)
			}
			if !slices.Equal(tt.given, before) {
				t.Errorf("the caller's slice changed to %q", tt.given)
			}
		})
	}
}

func TestAMarkedChildKeepsTheMarksItWasGiven(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	marks := func(inherited ...string) []string {
		var out bytes.Buffer
		c := sh(t, "env")
		c.Env = append(c.Env, inherited...)
		c.Mark, c.Stdout = true, &out
		if _, err := proc.Run(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, v := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(v, "_RATCHET_CHILD_") {
				found = append(found, v)
			}
		}
		return found
	}
	// The second is a Ratchet that the first child runs, whose child has to keep
	// the mark that the outer sweep looks for.
	outer := marks()
	if len(outer) != 1 {
		t.Fatalf("marks %q, want one", outer)
	}
	inner := marks(outer...)
	if len(inner) != 2 || !slices.Contains(inner, outer[0]) {
		t.Errorf("marks %q, want the outer %q and one more", inner, outer)
	}
}

func TestAChildStartsInItsFolderAndItsOwnGroup(t *testing.T) {
	t.Parallel()

	c := sh(t, "pwd -P >dir; echo $$ >pid; read x")
	input, release := io.Pipe()
	c.Stdin = input
	done := start(t.Context(), t, c)
	defer func() { _ = release.Close() }()

	pid := pidIn(t, filepath.Join(c.Dir, "pid"))
	group, err := syscall.Getpgid(pid)
	if err != nil || group != pid {
		t.Errorf("the child %d is in group %d: %v", pid, group, err)
	}
	want, err := filepath.EvalSymlinks(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := line(t, filepath.Join(c.Dir, "dir")); got != want {
		t.Errorf("the child started in %q, want %q", got, want)
	}
	if err := release.Close(); err != nil {
		t.Fatal(err)
	}
	wait(t, done)
}

func TestAChildsInput(t *testing.T) {
	t.Parallel()

	file := filepath.Join(t.TempDir(), "input")
	if err := os.WriteFile(file, []byte("from a file"), 0o600); err != nil {
		t.Fatal(err)
	}
	opened, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = opened.Close() })

	tests := []struct {
		name   string
		script string
		input  io.Reader
		want   string
		// offset is where the input file is left, when the input is one.
		offset int64
	}{
		{
			name:   "none is /dev/null",
			script: "[ /dev/stdin -ef /dev/null ] && echo null; cat",
			want:   "null\n",
		},
		{
			name:   "a reader",
			script: "cat",
			input:  strings.NewReader("a brief"),
			want:   "a brief",
		},
		// The child's reads move the offset that the test's descriptor has, so
		// they are of the file itself. Copied through a pipe, all of it is read.
		{
			name:   "a file is the child's own input",
			script: "dd bs=1 count=4 2>/dev/null",
			input:  opened,
			want:   "from",
			offset: 4,
		},
		{
			name:   "not all of it read",
			script: "echo done",
			input:  strings.NewReader(strings.Repeat("x", 1024*1024)),
			want:   "done\n",
		},
		{
			// A process left behind holds the pipe without reading it.
			name:   "held open and not read",
			script: "exec 3<&0; sleep 30 <&3 3<&- >/dev/null 2>&1 & echo $!",
			input:  strings.NewReader(strings.Repeat("x", 1024*1024)),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			c := sh(t, tt.script)
			c.Stdin, c.Stdout = tt.input, &out
			f := wait(t, start(t.Context(), t, c))
			if f.err != nil || f.result.End != proc.EndExited || f.result.Code != 0 {
				t.Fatalf("result %+v: %v", f.result, f.err)
			}
			if tt.want == "" {
				ours(t, out.String())
			} else if out.String() != tt.want {
				t.Errorf("the child printed %q, want %q", out.String(), tt.want)
			}
			if tt.offset != 0 {
				at, err := opened.Seek(0, io.SeekCurrent)
				if err != nil || at != tt.offset {
					t.Errorf("the input is read to %d, want %d: %v", at, tt.offset, err)
				}
			}
		})
	}
}

func TestAFailingInputIsAnError(t *testing.T) {
	t.Parallel()

	broken := errors.New("broken reader")
	c := sh(t, "cat")
	c.Stdin = iotest.ErrReader(broken)
	result, err := proc.Run(t.Context(), c)
	if !errors.Is(err, broken) || result.End != proc.EndExited {
		t.Errorf("result %+v: %v", result, err)
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

func TestAChildsOutput(t *testing.T) {
	t.Parallel()

	t.Run("one writer gets one pipe", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		c := sh(t, "[ /dev/stdout -ef /dev/stderr ] && echo same; echo out; echo err >&2")
		c.Stdout, c.Stderr = &out, &out
		if _, err := proc.Run(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if out.String() != "same\nout\nerr\n" {
			t.Errorf("output %q", out.String())
		}
	})
	t.Run("two writers", func(t *testing.T) {
		t.Parallel()
		var out, errs bytes.Buffer
		c := sh(t, "echo out; echo err >&2")
		c.Stdout, c.Stderr = &out, &errs
		if _, err := proc.Run(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if out.String() != "out\n" || errs.String() != "err\n" {
			t.Errorf("output %q and %q", out.String(), errs.String())
		}
	})
	t.Run("none is /dev/null", func(t *testing.T) {
		t.Parallel()
		result, err := proc.Run(t.Context(), sh(t, "[ /dev/stdout -ef /dev/null ] && [ /dev/stderr -ef /dev/null ]"))
		if err != nil || result.Code != 0 {
			t.Errorf("result %+v: %v", result, err)
		}
	})
	t.Run("a writer that cannot be compared", func(t *testing.T) {
		t.Parallel()
		w := writerFunc(func(p []byte) (int, error) { return len(p), nil })
		c := sh(t, "echo out; echo err >&2")
		c.Stdout, c.Stderr = w, w
		if _, err := proc.Run(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a writer that fails", func(t *testing.T) {
		t.Parallel()
		full := errors.New("no space")
		// The child writes more than a pipe holds, and still ends.
		c := sh(t, "head -c 1000000 /dev/zero; exit 4")
		c.Stdout = writerFunc(func([]byte) (int, error) { return 0, full })
		f := wait(t, start(t.Context(), t, c))
		if !errors.Is(f.err, full) || f.result.Code != 4 {
			t.Errorf("result %+v: %v", f.result, f.err)
		}
	})
}

func TestAProcessLeftHoldingTheOutput(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	c := sh(t, "sleep 30 & echo $!; exit 7")
	c.Stdout, c.KillAfterDuration = &out, 500*time.Millisecond
	f := wait(t, start(t.Context(), t, c))
	// The child is not marked, so what it left is not stopped.
	pid := ours(t, out.String())
	if !errors.Is(f.err, proc.ErrOutputHeld) || f.result.End != proc.EndExited || f.result.Code != 7 {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if !running(pid) {
		t.Errorf("process %d was stopped", pid)
	}
}

func TestACancelAfterTheChildExitedKeepsItsStatus(t *testing.T) {
	t.Parallel()

	c := sh(t, "sleep 30 & echo $! >left; echo $$ >pid; exit 7")
	// The process left behind holds the output, so Run is waiting for it, and
	// for far longer than the test takes.
	c.Stdout, c.KillAfterDuration = io.Discard, 20*time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)

	left := pidIn(t, filepath.Join(c.Dir, "left"))
	child := pidIn(t, filepath.Join(c.Dir, "pid"))
	// It is not waited for while its group can still be signaled.
	testutil.Wait(t, func() (string, bool) {
		return "the child has not exited", proc.HasExited(child)
	})
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndExited || f.result.Code != 7 {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if took := f.after.Sub(canceled); took > 10*time.Second {
		t.Errorf("Run returned %v after the cancel", took)
	}
	if running(left) {
		t.Errorf("process %d is still running", left)
	}
}

// endsWithTheChild is a context whose Done is not asked for until the child has
// exited, and is then closed, so that Run finds both at once.
type endsWithTheChild struct {
	context.Context
	t    *testing.T
	file string
}

func (c endsWithTheChild) Err() error { return nil }

func (c endsWithTheChild) Done() <-chan struct{} {
	testutil.Wait(c.t, func() (string, bool) {
		content, err := os.ReadFile(c.file)
		pid, bad := strconv.Atoi(strings.TrimSpace(string(content)))
		return "the child has not exited", err == nil && bad == nil && !running(pid)
	})
	closed := make(chan struct{})
	close(closed)
	return closed
}

func TestAChildThatExitedAsTheContextEndedKeepsItsStatus(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for range 20 {
		c := sh(t, "echo $$ >pid; exit 7")
		result, err := proc.Run(endsWithTheChild{Context: t.Context(), t: t, file: filepath.Join(c.Dir, "pid")}, c)
		if err != nil || result.End != proc.EndExited || result.Code != 7 {
			t.Fatalf("result %+v: %v", result, err)
		}
	}
}

func TestHowAChildEnds(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		script string
		end    proc.End
		code   int
		signal syscall.Signal
	}{
		{
			name:   "success",
			script: "exit 0",
			end:    proc.EndExited,
		},
		{
			name:   "failure",
			script: "exit 3",
			end:    proc.EndExited,
			code:   3,
		},
		{
			name:   "a signal",
			script: "kill -TERM $$",
			end:    proc.EndSignaled,
			signal: syscall.SIGTERM,
		},
		{
			name:   "a kill",
			script: "kill -KILL $$",
			end:    proc.EndSignaled,
			signal: syscall.SIGKILL,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			result, err := proc.Run(t.Context(), sh(t, tt.script))
			if err != nil || result.End != tt.end || result.Code != tt.code || result.Signal != tt.signal || result.Left != nil {
				t.Errorf("result %+v: %v", result, err)
			}
		})
	}
	t.Run("not started", func(t *testing.T) {
		t.Parallel()
		c := sh(t, "")
		c.Path = filepath.Join(c.Dir, "absent")
		result, err := proc.Run(t.Context(), c)
		if !errors.Is(err, os.ErrNotExist) || result.End != 0 {
			t.Errorf("result %+v: %v", result, err)
		}
	})
}

// A child that traps SIGTERM and exits 0 was still stopped, and its trap shows
// that SIGTERM came before SIGKILL.
const trapsTerm = "trap 'echo term >termed; exit 0' TERM; echo >ready; while :; do sleep 0.05; done"

func TestATimeoutAndACancel(t *testing.T) {
	t.Parallel()

	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		// The trap may not be set when the timeout passes, so only the end is
		// asserted.
		c := sh(t, "sleep 30")
		c.TimeoutDuration = 50 * time.Millisecond
		f := wait(t, start(t.Context(), t, c))
		if f.err != nil || f.result.End != proc.EndTimedOut || f.result.Code != 0 || f.result.Signal != 0 {
			t.Errorf("result %+v: %v", f.result, f.err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		t.Parallel()
		c := sh(t, trapsTerm)
		c.KillAfterDuration = 20 * time.Second
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := start(ctx, t, c)
		line(t, filepath.Join(c.Dir, "ready"))
		cancel()
		f := wait(t, done)
		if f.err != nil || f.result.End != proc.EndCanceled || f.result.Code != 0 {
			t.Errorf("result %+v: %v", f.result, f.err)
		}
		if got := line(t, filepath.Join(c.Dir, "termed")); got != "term" {
			t.Errorf("the trap wrote %q", got)
		}
	})
	t.Run("the context's deadline is a cancel", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		c := sh(t, "sleep 30")
		c.TimeoutDuration = time.Minute
		f := wait(t, start(ctx, t, c))
		if f.err != nil || f.result.End != proc.EndCanceled {
			t.Errorf("result %+v: %v", f.result, f.err)
		}
	})
	t.Run("canceled before the start", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		c := sh(t, "echo >ran")
		result, err := proc.Run(ctx, c)
		if err != nil || result.End != proc.EndCanceled {
			t.Errorf("result %+v: %v", result, err)
		}
		if _, err := os.Stat(filepath.Join(c.Dir, "ran")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the command ran: %v", err)
		}
	})
}

func TestEveryProcessOfTheGroupIsStopped(t *testing.T) {
	t.Parallel()

	// The child dies on SIGTERM, and the other process of its group does not.
	c := sh(t, `sh -c 'trap "" TERM; echo $$ >other; exec sleep 30' & wait`)
	c.KillAfterDuration = 100 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	other := pidIn(t, filepath.Join(c.Dir, "other"))
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled || f.result.Left != nil {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if running(other) {
		t.Errorf("process %d is still running", other)
	}
}

func TestAProcessOfTheGroupHasTheWholeWaitToEnd(t *testing.T) {
	t.Parallel()

	// The child ends at once, and the other process of its group takes a while
	// to clean up.
	c := sh(t, `sh -c 'trap "sleep 0.3; echo clean >cleaned; exit" TERM; echo >ready; while :; do sleep 0.05; done' >/dev/null 2>&1 & wait`)
	c.KillAfterDuration = 20 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	line(t, filepath.Join(c.Dir, "ready"))
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if content, err := os.ReadFile(filepath.Join(c.Dir, "cleaned")); string(content) != "clean\n" {
		t.Errorf("the process was not left to clean up: %q %v", content, err)
	}
	if took := f.after.Sub(canceled); took > 10*time.Second {
		t.Errorf("Run returned %v after the cancel, though all had ended", took)
	}
}

// leave moves this process to its parent's group, records its id, and waits.
func leave(file string, ignore bool) error {
	group, err := syscall.Getpgid(os.Getppid())
	if err != nil {
		return err
	}
	if err := syscall.Setpgid(0, group); err != nil {
		return err
	}
	terms := make(chan os.Signal, 1)
	signal.Notify(terms, syscall.SIGTERM)
	if ignore {
		signal.Ignore(syscall.SIGTERM)
	}
	if err := os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return err
	}
	select {
	case <-terms:
		return os.WriteFile(file+".termed", nil, 0o600)
	case <-time.After(30 * time.Second):
		return nil
	}
}

func TestAChildThatLeftItsGroupIsStillStopped(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	c := sh(t, "")
	file := filepath.Join(c.Dir, "pid")
	c.Path, c.Args = binary, []string{leaveGroup, file}
	// The child ends as soon as it has the SIGTERM.
	c.KillAfterDuration = 20 * time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	pid := pidIn(t, file)
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled || f.result.Left != nil {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if running(pid) {
		t.Errorf("process %d is still running", pid)
	}
	if _, err := os.Stat(file + ".termed"); err != nil {
		t.Errorf("it had no SIGTERM: %v", err)
	}
	if took := f.after.Sub(canceled); took > 10*time.Second {
		t.Errorf("Run returned %v after the cancel", took)
	}
}

func TestACommandThatWouldTakeFromRatchetsProcessIsRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		want   string
		change func(*proc.Cmd)
	}{
		{
			name:   "a nil environment",
			want:   "Env is nil",
			change: func(c *proc.Cmd) { c.Env = nil },
		},
		{
			name:   "a nil environment with additions",
			want:   "Env is nil",
			change: func(c *proc.Cmd) { c.Env, c.Set = nil, []string{path} },
		},
		{
			name:   "a bare name",
			want:   "absolute path",
			change: func(c *proc.Cmd) { c.Path = "sh" },
		},
		{
			name:   "a relative path",
			want:   "absolute path",
			change: func(c *proc.Cmd) { c.Path = "bin/sh" },
		},
		{
			name:   "no folder",
			want:   "absolute folder",
			change: func(c *proc.Cmd) { c.Dir = "" },
		},
		{
			name:   "a relative folder",
			want:   "absolute folder",
			change: func(c *proc.Cmd) { c.Dir = "." },
		},
		{
			name:   "a negative timeout",
			want:   "negative",
			change: func(c *proc.Cmd) { c.TimeoutDuration = -1 },
		},
		{
			name:   "a negative wait",
			want:   "negative",
			change: func(c *proc.Cmd) { c.KillAfterDuration = -1 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := sh(t, "exit 0")
			tt.change(&c)
			result, err := proc.Run(t.Context(), c)
			if err == nil || !strings.Contains(err.Error(), tt.want) || result.End != 0 {
				t.Errorf("result %+v, error %v, want one with %q", result, err, tt.want)
			}
		})
	}
}

func TestLookPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	for name, mode := range map[string]os.FileMode{"a/tool": 0o600, "b/tool": 0o700, "c/tool": 0o700, "d/tool/x": 0o700} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, mode); err != nil {
			t.Fatal(err)
		}
	}
	list := func(dirs ...string) string { return "PATH=" + strings.Join(dirs, string(os.PathListSeparator)) }
	in := func(dir string) string { return filepath.Join(root, dir) }
	// A relative entry that would find b/tool from the test's own folder.
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(wd, in("b"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := proc.LookPath("tool", []string{list(in("c")), list(relative, "", in("d"), in("a"), in("b"), in("c"))})
	if err != nil || got != in("b/tool") {
		t.Errorf("found %q: %v", got, err)
	}
	refused := []struct {
		name string
		from []string
	}{
		{
			name: "tool",
			from: []string{list(relative)},
		},
		{
			name: "absent",
			from: []string{list(in("b"))},
		},
		{
			name: "b/tool",
			from: []string{list(root)},
		},
		{
			name: "",
			from: []string{list(in("b"))},
		},
		{
			name: "tool",
			from: []string{},
		},
	}
	for _, tt := range refused {
		if got, err := proc.LookPath(tt.name, tt.from); err == nil {
			t.Errorf("LookPath(%q, %q) found %q", tt.name, tt.from, got)
		}
	}
}

// apart returns a command whose script can run "$0" new-session to leave a
// process in a session of its own.
func apart(t *testing.T, script string) proc.Cmd {
	t.Helper()
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	c := sh(t, script)
	c.Args = append(c.Args, binary)
	return c
}

// away is a script that leaves the command running in another session, with its
// id in the file left, and goes on once it is there.
func away(command string) string {
	return "\"$0\" new-session left " + command + " & while [ ! -s left ]; do sleep 0.01; done; "
}

// The time in the caller's Write does not count toward the wait for output, which
// is left at its 5 seconds. The child has exited long before the caller is done,
// with output still to be read. A pipe can be as small as 8 KiB, so the child
// writes less than that, in two parts, the second once the first is read.
func TestASlowCallerLosesNoOutput(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()
	testutil.Covers(t, "ENG-17/8")

	c := sh(t, "head -c 4000 /dev/zero; while [ ! -e go ]; do sleep 0.01; done; head -c 4000 /dev/zero; echo $$ >pid")
	writing, release := make(chan struct{}), make(chan struct{})
	free := sync.OnceFunc(func() { close(release) })
	// A test that fails lets the Write return, so that Run does.
	defer free()
	read := 0
	c.Stdout = writerFunc(func(p []byte) (int, error) {
		if read == 0 {
			close(writing)
			<-release
		}
		read += len(p)
		return len(p), nil
	})
	done := start(t.Context(), t, c)
	<-writing
	if err := os.WriteFile(filepath.Join(c.Dir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	child := pidIn(t, filepath.Join(c.Dir, "pid"))
	testutil.Wait(t, func() (string, bool) {
		return "the child has not exited", proc.HasExited(child)
	})
	// The time is what is tested: longer than the wait for output.
	time.Sleep(5500 * time.Millisecond)
	free()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndExited || read != 8000 {
		t.Errorf("read %d bytes, result %+v: %v", read, f.result, f.err)
	}
}

// What is left behind can go on writing, so the wait is for all the reads
// together, and what is read after the child has a limit too.
func TestAProcessThatGoesOnWritingIsGivenUpOn(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	for name, tt := range map[string]struct {
		script    string
		killAfter time.Duration
	}{
		"now and then": {
			script:    "while :; do echo .; sleep 0.02; done",
			killAfter: 500 * time.Millisecond,
		},
		"without end": {
			script:    "exec yes",
			killAfter: 20 * time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			testutil.Slow(t)
			t.Parallel()
			c := apart(t, away("sh -c '"+tt.script+"'"))
			c.Stdout, c.KillAfterDuration = io.Discard, tt.killAfter
			began := time.Now()
			f := wait(t, start(t.Context(), t, c))
			if !errors.Is(f.err, proc.ErrOutputHeld) || f.result.End != proc.EndExited {
				t.Errorf("result %+v: %v", f.result, f.err)
			}
			if took := f.after.Sub(began); took > 10*time.Second {
				t.Errorf("Run returned after %v", took)
			}
		})
	}
}

// wrapped has a type with equality, and a value without.
type wrapped struct {
	io.Writer
}

func TestAWriterWithNoEqualityIsNotCompared(t *testing.T) {
	t.Parallel()

	w := wrapped{Writer: writerFunc(func(p []byte) (int, error) { return len(p), nil })}
	c := sh(t, "echo a; echo b >&2")
	c.Stdout, c.Stderr = w, w
	if f := wait(t, start(t.Context(), t, c)); f.err != nil {
		t.Error(f.err)
	}
}

func TestAWriterErrorDoesNotHideHeldOutput(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	broken := errors.New("broken writer")
	c := apart(t, away("sleep 30")+"echo a")
	c.Stdout = writerFunc(func([]byte) (int, error) { return 0, broken })
	c.Stderr, c.KillAfterDuration = io.Discard, 300*time.Millisecond
	f := wait(t, start(t.Context(), t, c))
	if !errors.Is(f.err, broken) || !errors.Is(f.err, proc.ErrOutputHeld) {
		t.Error(f.err)
	}
}

// The child ignores SIGTERM and something out of reach holds its output, so the
// cancel waits for both.
func TestACancelHasOneLimit(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	c := apart(t, away("sleep 30")+"trap '' TERM; echo >ready; exec sleep 30")
	c.Stdout, c.KillAfterDuration = io.Discard, 4*time.Second
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	line(t, filepath.Join(c.Dir, "ready"))
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if !errors.Is(f.err, proc.ErrOutputHeld) || f.result.End != proc.EndCanceled {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	// One limit is about KillAfterDuration and a second. A wait of its own for the output,
	// after the stop, would be twice KillAfterDuration, which this bound is under.
	if took := f.after.Sub(canceled); took < c.KillAfterDuration || took > c.KillAfterDuration+3*time.Second {
		t.Errorf("Run returned %v after the cancel", took)
	}
}

// The group is empty, and the child is waited for all the same.
func TestAChildThatLeftItsGroupAndIgnoresSIGTERMIsKilled(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	c := sh(t, "")
	file := filepath.Join(c.Dir, "left")
	c.Path, c.Args, c.KillAfterDuration = binary, []string{leaveGroupDeaf, file}, 2500*time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	pid := pidIn(t, file)
	canceled := time.Now()
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled || f.result.Left != nil || running(pid) {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if took := f.after.Sub(canceled); took < c.KillAfterDuration || took > c.KillAfterDuration+5*time.Second {
		t.Errorf("Run returned %v after the cancel", took)
	}
}

// leaveWhenTold records the process's id, and on SIGTERM moves to its parent's
// group, where a signal to its own group no longer reaches it.
func leaveWhenTold(file string) error {
	group, err := syscall.Getpgid(os.Getppid())
	if err != nil {
		return err
	}
	terms := make(chan os.Signal, 1)
	signal.Notify(terms, syscall.SIGTERM)
	if err := os.WriteFile(file, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600); err != nil {
		return err
	}
	<-terms
	if err := syscall.Setpgid(0, group); err != nil {
		return err
	}
	select {
	case <-terms:
		return os.WriteFile(file+".again", nil, 0o600)
	case <-time.After(30 * time.Second):
		return nil
	}
}

func TestAChildThatLeavesItsGroupWhileItIsStoppedIsKilled(t *testing.T) {
	testutil.Slow(t)
	t.Parallel()

	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	c := sh(t, "")
	file := filepath.Join(c.Dir, "left")
	c.Path, c.Args, c.KillAfterDuration = binary, []string{leaveGroupLate, file}, 2*time.Second
	// Its mark is how it is also found, and it has had its SIGTERM.
	c.Mark = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := start(ctx, t, c)
	pid := pidIn(t, file)
	cancel()
	f := wait(t, done)
	if f.err != nil || f.result.End != proc.EndCanceled || f.result.Left != nil || running(pid) {
		t.Errorf("result %+v: %v", f.result, f.err)
	}
	if _, err := os.Lstat(file + ".again"); !os.IsNotExist(err) {
		t.Errorf("it got a second SIGTERM: %v", err)
	}
}
